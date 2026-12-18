package documentscan

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"MLC_GO/internal/pkg/logHG"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const hgDispatchTimeout = 6 * time.Minute // 每次作业，包括原件读取、解码和结果提交的预算。

// HGRunScanDispatcher 在独立可信进程串行领取工作、维护活跃租约并回收已撤销对象。
// sandbox 为 nil 时只执行元数据和对象清理，云端上传可关闭而回收继续。
func (s *HGScanService) HGRunScanDispatcher(ctx context.Context, sandbox HGScanSandbox, scratch string) error {
	if scratch == "" {
		scratch = os.TempDir()
	}
	abs, err := filepath.Abs(scratch)
	if err != nil {
		return errors.New("扫描暂存目录无效")
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return errors.New("扫描暂存目录不可用")
	}
	workerID := uuid.NewString()
	if sandbox == nil {
		s.hgDispatchMaintenance(ctx)
		return nil
	}
	renderPipeline, err := s.hgProbeScanReady(ctx, sandbox, workerID, 30*time.Second)
	if err != nil {
		return err
	}
	maintenance := make(chan struct{})
	go func() {
		defer close(maintenance)
		s.hgDispatchMaintenance(ctx)
	}()
	var ready atomic.Bool
	ready.Store(true)
	readiness := make(chan struct{})
	go func() {
		defer close(readiness)
		s.hgMaintainScanReadiness(ctx, sandbox, workerID, renderPipeline, &ready)
	}()
	defer func() {
		<-maintenance
		<-readiness
		budget, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.repo.db.ExecContext(budget, SQL.HGScanWorkerUnreadySQL, workerID)
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if ready.Load() {
			query, cancel := context.WithTimeout(ctx, 4*time.Second)
			lease, err := s.hgClaimScanJob(query, renderPipeline)
			cancel()
			if err == nil && lease != nil {
				s.hgDispatchLease(ctx, sandbox, *lease, abs)
				continue
			}
			if err != nil && ctx.Err() == nil {
				logHG.ErrFInfo("扫描队列领取失败：error_class=%s", hgerrors.Resolve(err).Key)
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return nil
}

// hgProbeScanReady 仅在隔离运行时实际可执行自检时续发能力回执。
func (s *HGScanService) hgProbeScanReady(ctx context.Context, sandbox HGScanSandbox, id string, timeout time.Duration) (string, error) {
	probe, stop := context.WithTimeout(ctx, timeout)
	caps, err := sandbox.HGProbe(probe)
	stop()
	if err != nil || (caps.RenderPipeline != "" && caps.RenderPipeline != wire.HGCVPipeline) {
		return "", errors.New("扫描隔离引擎自检未通过")
	}
	snapshot, err := json.Marshal(caps)
	if err != nil {
		return "", err
	}
	query, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err = s.repo.db.ExecContext(query, SQL.HGScanWorkerReadySQL, id, wire.HGPipeline, snapshot, snapshot)
	return caps.RenderPipeline, hgScanDBError(err)
}

// hgMaintainScanReadiness 独立于清理与任务解码，在运行时故障后停止领取和宣告就绪。
func (s *HGScanService) hgMaintainScanReadiness(ctx context.Context, sandbox HGScanSandbox, id, renderPipeline string, ready *atomic.Bool) {
	tick := time.NewTicker(18 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			current, err := s.hgProbeScanReady(ctx, sandbox, id, 8*time.Second)
			healthy := err == nil && current == renderPipeline // 固定镜像不应在同一进程中改变能力。
			previous := ready.Swap(healthy)
			if !healthy && ctx.Err() == nil {
				query, cancel := context.WithTimeout(ctx, 3*time.Second)
				_, _ = s.repo.db.ExecContext(query, SQL.HGScanWorkerUnreadySQL, id)
				cancel()
				if previous {
					logHG.ErrFInfo("扫描引擎已暂停：runtime_unavailable")
				}
			} else if !previous && healthy {
				logHG.DebugFInfo("扫描隔离引擎恢复就绪：opencv=%s pipeline=%s render_pipeline=%s", wire.HGOpenCVVersion, wire.HGPipeline, renderPipeline)
			}
		}
	}
}

// hgDispatchMaintenance 每周期做固定批量；不在持锁或对外请求时调用其他下游。
func (s *HGScanService) hgDispatchMaintenance(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	nextSample := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		// 独立预算防止一个坏对象或慢请求占用整轮回收；每轮最多尝试三个对象。
		for _, task := range []func(context.Context) error{s.HGRecoverScanLeases, s.HGExpireScanBatch,
			s.HGCleanScanOnce, s.HGCleanScanOnce, s.HGCleanScanOnce} {
			budget, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := task(budget)
			cancel()
			if err != nil && ctx.Err() == nil {
				logHG.ErrFInfo("扫描回收周期存在失败：error_class=%s", hgerrors.Resolve(err).Key)
			}
		}
		budget, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, _ = s.repo.db.ExecContext(budget, SQL.HGScanDropExpiredWorkersSQL)
		cancel()
		if !time.Now().Before(nextSample) {
			s.hgSampleScanBacklog(ctx)
			nextSample = time.Now().Add(time.Minute)
		}
	}
}

// hgSampleScanBacklog 输出可聚合的队列和回收滞留时间，不记录用户、任务或对象信息。
func (s *HGScanService) hgSampleScanBacklog(ctx context.Context) {
	budget, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var queueSeconds, cleanupSeconds int64
	var exhausted bool
	if err := s.repo.db.QueryRowContext(budget, SQL.HGScanBacklogSampleSQL).Scan(&queueSeconds, &cleanupSeconds, &exhausted); err != nil {
		return
	}
	logHG.DebugFInfo("扫描队列采样：queue_wait_seconds=%d cleanup_wait_seconds=%d cleanup_exhausted=%t",
		queueSeconds, cleanupSeconds, exhausted)
	if exhausted || cleanupSeconds >= 900 {
		logHG.ErrFInfo("扫描对象回收需要检查：cleanup_wait_seconds=%d cleanup_exhausted=%t", cleanupSeconds, exhausted)
	}
}

func (s *HGScanService) hgDispatchLease(parent context.Context, sandbox HGScanSandbox, lease HGScanLease, scratch string) {
	started := time.Now()
	budget, stopBudget := context.WithTimeout(parent, hgDispatchTimeout)
	defer stopBudget()
	ctx, cancel := context.WithCancelCause(budget)
	defer cancel(nil)
	var progress atomic.Uint32
	heartbeat := make(chan struct{})
	go func() {
		defer close(heartbeat)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				query, stop := context.WithTimeout(ctx, 4*time.Second)
				err := s.HGHeartbeatScanJob(query, lease, uint8(progress.Load()))
				stop()
				if err != nil {
					cancel(err) // 删除、租约丢失或 DB 不可用都会终止正在执行的隔离任务。
					return
				}
			}
		}
	}()
	failure, err := s.hgRunScanSandbox(ctx, sandbox, lease, scratch, &progress)
	cause := context.Cause(ctx)
	cancel(nil)
	<-heartbeat
	if err == nil && failure.Key == "" {
		logHG.DebugFInfo("扫描作业完成：operation=%s pipeline=%s attempt=%d elapsed_ms=%d", lease.Spec.Operation, lease.Spec.Pipeline, lease.Attempt, time.Since(started).Milliseconds())
		return
	}
	if parent.Err() != nil || errors.Is(cause, hgerrors.HGCommonConflict) || errors.Is(err, hgerrors.HGCommonConflict) {
		return
	}
	if failure.Key == "" {
		failure.Key = "io_unavailable"
		if errors.Is(cause, context.DeadlineExceeded) {
			failure.Key = "timeout"
		}
	}
	query, stop := context.WithTimeout(parent, 4*time.Second)
	defer stop()
	if err := s.HGFailScanJob(query, lease, failure.Key, failure.Page); err != nil && !errors.Is(err, hgerrors.HGCommonConflict) {
		logHG.ErrFInfo("扫描作业失败回执未提交：error_class=%s", hgerrors.Resolve(err).Key)
	}
	logHG.ErrFInfo("扫描作业未成功：operation=%s error_class=%s elapsed_ms=%d",
		lease.Spec.Operation, failure.Key, time.Since(started).Milliseconds())
}

func (s *HGScanService) hgRunScanSandbox(ctx context.Context, sandbox HGScanSandbox, lease HGScanLease, scratch string,
	progress *atomic.Uint32) (wire.HGFailure, error) {
	work, err := os.MkdirTemp(scratch, "hg-scan-")
	if err != nil {
		return wire.HGFailure{}, err
	}
	defer os.RemoveAll(work)
	input, output := filepath.Join(work, "in"), filepath.Join(work, "out")
	if err := os.Mkdir(input, 0700); err != nil {
		return wire.HGFailure{}, err
	}
	if err := os.Mkdir(output, 0700); err != nil {
		return wire.HGFailure{}, err
	}
	_, _, ids, err := hgScanSnapshot(lease.Spec)
	if err != nil {
		return wire.HGFailure{}, err
	}
	request := wire.HGRequest{Spec: lease.Spec, Sources: make([]wire.HGSource, 0, len(ids))}
	var total int64
	for _, id := range ids {
		source, err := s.hgStageScanInput(ctx, lease, id, input)
		if err != nil {
			return wire.HGFailure{}, err
		}
		total += source.Bytes
		if total > hgMaxScanTotalInput {
			return wire.HGFailure{Key: "resource_exhausted"}, nil
		}
		request.Sources = append(request.Sources, source)
	}
	data, err := json.Marshal(request)
	if err != nil {
		return wire.HGFailure{}, err
	}
	if err := os.WriteFile(filepath.Join(input, wire.HGRequestFile), data, 0600); err != nil {
		return wire.HGFailure{}, err
	}
	progress.Store(25)
	if err := sandbox.HGRun(ctx, input, output); err != nil {
		return hgReadScanFailure(output), err
	}
	progress.Store(90)
	return wire.HGFailure{}, s.hgPublishSandboxResult(ctx, lease, output)
}

func (s *HGScanService) hgStageScanInput(ctx context.Context, lease HGScanLease, id, dir string) (wire.HGSource, error) {
	body, meta, err := s.hgOpenScanWorkerSource(ctx, lease, id)
	if err != nil {
		return wire.HGSource{}, err
	}
	defer body.Close()
	if _, valid := hgScanUUID(id); !valid || meta.Bytes < 1 || meta.Bytes > hgMaxScanInput {
		return wire.HGSource{}, hgerrors.HGCommonUnprocessable
	}
	dst, err := os.OpenFile(filepath.Join(dir, id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return wire.HGSource{}, err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(body, meta.Bytes+1))
	if err := errors.Join(copyErr, dst.Close()); err != nil {
		return wire.HGSource{}, err
	}
	if written != meta.Bytes || !bytes.Equal(hash.Sum(nil), meta.SHA256[:]) {
		return wire.HGSource{}, hgerrors.HGCommonUnprocessable
	}
	return wire.HGSource{ID: id, MIME: meta.MIME, Bytes: written}, nil
}

func hgOpenSandboxOutput(dir, name string, limit int64) (*os.File, error) {
	path := filepath.Join(dir, name)
	// 调用方仅在容器退出后打开结果。禁止链接、设备、FIFO 和大小未知的产物。
	size, err := os.Lstat(path)
	if err != nil || !size.Mode().IsRegular() || size.Size() < 1 || size.Size() > limit {
		return nil, errors.New("隔离引擎结果不存在或超过容器协议限制")
	}
	return os.Open(path)
}

func hgReadScanFailure(dir string) wire.HGFailure {
	file, err := hgOpenSandboxOutput(dir, wire.HGFailureFile, 1024)
	if err != nil {
		return wire.HGFailure{}
	}
	defer file.Close()
	var failure wire.HGFailure
	if err := json.NewDecoder(io.LimitReader(file, 1024)).Decode(&failure); err != nil || failure.Page > wire.HGMaxPages {
		return wire.HGFailure{}
	}
	switch failure.Key {
	case "decode_failed", "geometry_mismatch", "page_invalid", "resource_exhausted", "ocr_unavailable", "unsupported_format":
		return failure
	default:
		return wire.HGFailure{}
	}
}

// hgPublishSandboxResult 在可信进程按实际字节验证格式并计算摘要，不信任容器声明或签名 URL。
func (s *HGScanService) hgPublishSandboxResult(ctx context.Context, lease HGScanLease, dir string) error {
	file, err := hgOpenSandboxOutput(dir, wire.HGResultFile, wire.HGMaxResultBytes)
	if err != nil {
		return err
	}
	defer file.Close()
	var head [512]byte
	n, err := file.ReadAt(head[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	mime := http.DetectContentType(head[:n])
	if lease.Spec.Operation == "inspect" {
		var manifest wire.HGInspection
		if err := json.NewDecoder(io.NewSectionReader(file, 0, 512<<10)).Decode(&manifest); err != nil ||
			len(manifest.Pages) < 1 || len(manifest.Pages) > wire.HGMaxSourcePages {
			return hgerrors.HGCommonUnprocessable
		}
		mime = "application/json"
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil || size < 1 || size > wire.HGMaxResultBytes {
		return hgerrors.HGCommonUnprocessable
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	result := HGScanUpload{Bytes: size, MIME: mime, Reader: file}
	copy(result.SHA256[:], hash.Sum(nil))
	return s.HGCompleteScanJob(ctx, lease, result)
}
