package documentscan

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
)

const hgMaxScanResultBytes = wire.HGMaxResultBytes // 每份私有结果的存储和流出上限，单位字节。

// HGScanLease 是可信调度器与隔离引擎的作业快照，不发给网页，不记录原图、坐标和租约值。
type HGScanLease struct {
	JobID     string        // 作业 UUID。
	Token     string        // 本次领取的随机令牌，心跳和提交必须匹配。
	Attempt   uint8         // 已领取次数，1–3。
	ExpiresAt time.Time     // 输入约束下的任务 UTC 到期时间。
	Spec      HGScanJobSpec // 按页面原序处理的只读快照。
}

// HGClaimScanJob 以短事务领取单件。如队列为空返回 (nil,nil)；计算和下载在事务外。
func (s *HGScanService) HGClaimScanJob(ctx context.Context) (*HGScanLease, error) {
	return s.hgClaimScanJob(ctx, wire.HGCVPipeline)
}

// hgClaimScanJob 让基础镜像继续处理旧作业；只有同进程通过新配方探测才可领取新版。
func (s *HGScanService) hgClaimScanJob(ctx context.Context, renderPipeline string) (*HGScanLease, error) {
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var snapshot []byte
	lease := &HGScanLease{Token: uuid.NewString()}
	err = tx.QueryRowContext(ctx, SQL.HGScanClaimJobSQL, wire.HGPipeline, renderPipeline).Scan(&lease.JobID, &snapshot, &lease.Attempt, &lease.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, hgScanDBError(err)
	}
	lease.Spec, err = hgDecodeScanJob(snapshot)
	if err != nil {
		return nil, hgerrors.Wrap(hgerrors.HGCommonInternalError, err)
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanSetLeaseSQL, lease.Token, time.Now().UTC().Add(hgScanLeaseTTL), lease.JobID)); err != nil {
		return nil, err
	}
	lease.Attempt++
	if err := tx.Commit(); err != nil {
		return nil, hgScanDBError(err)
	}
	return lease, nil
}

// HGOpenScanWorkerInput 只从本次租约关联的输入读取原件；调度器负责关闭返回的只读流。
func (s *HGScanService) HGOpenScanWorkerInput(ctx context.Context, lease HGScanLease, id string) (io.ReadCloser, error) {
	body, _, err := s.hgOpenScanWorkerSource(ctx, lease, id)
	return body, err
}

func (s *HGScanService) hgOpenScanWorkerSource(ctx context.Context, lease HGScanLease, id string) (io.ReadCloser, HGScanAssetMeta, error) {
	row, err := hgScanReadInput(s.repo.db.QueryRowContext(ctx, SQL.HGScanWorkerInputSQL, lease.JobID, lease.Token, id))
	if err != nil {
		return nil, HGScanAssetMeta{}, err
	}
	meta := HGScanAssetMeta{AssetID: row.assetID.String, Purpose: hgScanSourcePurpose, MIME: row.data.MIME, Bytes: row.data.Bytes}
	digest, err := hex.DecodeString(row.data.SHA256)
	if err != nil || len(digest) != len(meta.SHA256) || !row.assetID.Valid {
		return nil, HGScanAssetMeta{}, hgerrors.HGCommonUnavailable
	}
	copy(meta.SHA256[:], digest)
	body, err := s.assets.HGOpenPrivateScanAsset(ctx, meta)
	if err != nil || body == nil {
		return nil, HGScanAssetMeta{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	return body, meta, nil
}

// HGHeartbeatScanJob 续期活跃的租约并单调推进进度，100 只在事务成功提交后可见。
func (s *HGScanService) HGHeartbeatScanJob(ctx context.Context, lease HGScanLease, progress uint8) error {
	if progress >= 100 {
		return hgerrors.HGCommonInvalidParam
	}
	return hgScanOne(s.repo.db.ExecContext(ctx, SQL.HGScanHeartbeatSQL, progress, time.Now().UTC().Add(hgScanLeaseTTL),
		lease.JobID, lease.Token, progress))
}

// HGCompleteScanJob 接收隔离引擎的真实产物。预登记、私有存储写入后用租约和到期条件提交结果；
// 被取消、被抢租约或提交失败的产物仍留在回收队列。
func (s *HGScanService) HGCompleteScanJob(ctx context.Context, lease HGScanLease, output HGScanUpload) error {
	expected := "application/json"
	switch lease.Spec.Operation {
	case "convert":
		expected = "image/png"
	case "render":
		if lease.Spec.Output == nil {
			return hgerrors.HGCommonInvalidParam
		}
		switch lease.Spec.Output.Format {
		case "jpeg", "png":
			expected = "image/" + lease.Spec.Output.Format
		case "pdf":
			expected = "application/pdf"
		default:
			return hgerrors.HGCommonInvalidParam
		}
	case "inspect":
	default:
		return hgerrors.HGCommonInvalidParam
	}
	if output.Reader == nil || output.MIME != expected || output.Bytes < 1 || output.Bytes > hgMaxScanResultBytes {
		return hgerrors.HGCommonUnprocessable
	}
	meta := HGScanAssetMeta{AssetID: uuid.NewString(), Purpose: hgScanResultPurpose, MIME: output.MIME,
		Bytes: output.Bytes, SHA256: output.SHA256}
	if err := s.hgStageAsset(ctx, meta, output.Reader); err != nil {
		return err
	}
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanFinishJobSQL, meta.AssetID, meta.MIME, meta.Bytes,
		meta.SHA256[:], lease.JobID, lease.Token)); err != nil {
		return err
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanCommitObjectSQL, meta.AssetID, hgScanResultPurpose)); err != nil {
		return err
	}
	return hgScanDBError(tx.Commit())
}

// HGFailScanJob 接收固定失败类别。仅瞬态错误允许重试，最多两次；拒绝过期或被删除的租约。
func (s *HGScanService) HGFailScanJob(ctx context.Context, lease HGScanLease, key string, page uint8) error {
	state := "failed"
	available := time.Now().UTC()
	var publicKey any = key
	var failedPage any
	if page > hgMaxScanPages {
		return hgerrors.HGCommonInvalidParam
	}
	if page != 0 {
		failedPage = page
	}
	switch key {
	case "io_unavailable", "timeout":
		if lease.Attempt < 3 {
			state = "queued"
			available = available.Add(time.Duration(lease.Attempt) * 10 * time.Second)
			publicKey, failedPage = nil, nil
		}
	case "decode_failed", "geometry_mismatch", "page_invalid", "resource_exhausted", "ocr_unavailable", "unsupported_format":
	default:
		return hgerrors.HGCommonInvalidParam
	}
	return hgScanOne(s.repo.db.ExecContext(ctx, SQL.HGScanFailJobSQL, state, available, publicKey, failedPage, lease.JobID, lease.Token, lease.Attempt))
}

// HGRecoverScanLeases 以固定批次重新开放过期的作业及清理租约，供可信调度器周期调度。
func (s *HGScanService) HGRecoverScanLeases(ctx context.Context) error {
	if _, err := s.repo.db.ExecContext(ctx, SQL.HGScanRecoverJobsSQL); err != nil {
		return hgScanDBError(err)
	}
	_, err := s.repo.db.ExecContext(ctx, SQL.HGScanRecoverCleanupSQL)
	return hgScanDBError(err)
}

type hgScanCleanup struct {
	assetID string // 服务端生成的 UUID。
	purpose string // 私有清理路径标识，source/result。
	token   string // 临时清理租约，完成必须匹配。
}

// HGCleanScanOnce 在调用方控制的后台循环内处理至多一个对象。清理 I/O 与事务分开，重复删除须幂等。
func (s *HGScanService) HGCleanScanOnce(ctx context.Context) error {
	item, err := s.hgClaimCleanup(ctx)
	if err != nil || item == nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.assets.HGDeletePrivateScanAsset(ctx, item.purpose, item.assetID); err != nil {
		// 外部删除的结果未知时保留记录；来不及回写则由租约回收重试。
		_, retryErr := s.repo.db.ExecContext(ctx, SQL.HGScanDelayCleanupSQL, time.Now().UTC().Add(time.Minute), item.assetID, item.token)
		return errors.Join(hgerrors.Wrap(hgerrors.HGCommonUnavailable, err), hgScanDBError(retryErr))
	}
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := SQL.HGScanMarkInputCleanedSQL
	if item.purpose == hgScanResultPurpose {
		query = SQL.HGScanMarkJobCleanedSQL
	} else if _, err := tx.ExecContext(ctx, SQL.HGScanDropPendingInputSQL, item.assetID); err != nil {
		return hgScanDBError(err)
	}
	if _, err := tx.ExecContext(ctx, query, item.assetID); err != nil {
		return hgScanDBError(err)
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanFinishCleanupSQL, item.assetID, item.token)); err != nil {
		return err
	}
	return hgScanDBError(tx.Commit())
}

func (s *HGScanService) hgClaimCleanup(ctx context.Context) (*hgScanCleanup, error) {
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	item := &hgScanCleanup{token: uuid.NewString()}
	err = tx.QueryRowContext(ctx, SQL.HGScanClaimCleanupSQL).Scan(&item.assetID, &item.purpose)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, hgScanDBError(err)
	}
	if item.purpose != hgScanSourcePurpose && item.purpose != hgScanResultPurpose {
		return nil, hgerrors.HGCommonInternalError
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanSetCleanupLeaseSQL, item.token, time.Now().UTC().Add(hgScanLeaseTTL), item.assetID)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, hgScanDBError(err)
	}
	return item, nil
}

type hgScanOwnedID struct {
	owner string // JWT 所对应的本人身份。
	id    string // 扫描输入或作业 ID，取自固定索引。
}

// HGExpireScanBatch 以分页预算将已到期对象撤销，并在保留期之后删除空墓碑。
func (s *HGScanService) HGExpireScanBatch(ctx context.Context) error {
	inputs, err := hgScanOwnedIDs(s.repo.db.QueryContext(ctx, SQL.HGScanExpiredInputsSQL))
	if err != nil {
		return err
	}
	for _, ref := range inputs {
		if _, err := s.HGDeleteScanInput(ctx, ref.owner, ref.id); err != nil && !errors.Is(err, hgerrors.HGCommonNotFound) {
			return err
		}
	}
	for _, state := range []string{"queued", "running", "succeeded", "failed"} {
		jobs, err := hgScanOwnedIDs(s.repo.db.QueryContext(ctx, SQL.HGScanExpiredJobsSQL, state))
		if err != nil {
			return err
		}
		for _, ref := range jobs {
			if _, err := s.HGDeleteScanJob(ctx, ref.owner, ref.id); err != nil && !errors.Is(err, hgerrors.HGCommonNotFound) {
				return err
			}
		}
	}
	olderThan := time.Now().UTC().Add(-hgScanTTL)
	for _, state := range []string{"deleted", "cancelled"} {
		jobs, err := hgScanOwnedIDs(s.repo.db.QueryContext(ctx, SQL.HGScanFindRetiredJobsSQL, state, olderThan))
		if err != nil {
			return err
		}
		for _, ref := range jobs {
			if err := s.hgDropScanJob(ctx, ref, olderThan); err != nil {
				return err
			}
		}
	}
	_, err = s.repo.db.ExecContext(ctx, SQL.HGScanDropInputTombstonesSQL, olderThan)
	if err != nil {
		return hgScanDBError(err)
	}
	_, err = s.repo.db.ExecContext(ctx, SQL.HGScanDropDailyQuotaSQL)
	return hgScanDBError(err)
}

func hgScanOwnedIDs(rows *sql.Rows, err error) ([]hgScanOwnedID, error) {
	if err != nil {
		return nil, hgScanDBError(err)
	}
	defer rows.Close()
	var items []hgScanOwnedID
	for rows.Next() {
		var item hgScanOwnedID
		if err := rows.Scan(&item.owner, &item.id); err != nil {
			return nil, hgScanDBError(err)
		}
		items = append(items, item)
	}
	return items, hgScanDBError(rows.Err())
}

func (s *HGScanService) hgDropScanJob(ctx context.Context, ref hgScanOwnedID, olderThan time.Time) error {
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := hgScanReadJob(tx.QueryRowContext(ctx, SQL.HGScanLockJobSQL, ref.owner, ref.id))
	if errors.Is(err, hgerrors.HGCommonNotFound) {
		return nil // 另一个清理任务已经移除该墓碑。
	}
	if err != nil {
		return err
	}
	if (row.data.State != "deleted" && row.data.State != "cancelled") || row.data.ExpiresAt.After(olderThan) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, SQL.HGScanDropJobRefsSQL, ref.owner, ref.id); err != nil {
		return hgScanDBError(err)
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanDropJobTombstoneSQL, ref.owner, ref.id, olderThan)); err != nil {
		return err
	}
	return hgScanDBError(tx.Commit())
}
