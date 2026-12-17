package documentscan

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
)

// HGScanAssets 由已验证的扫描专用私有存储实现；ID 由服务随机生成、不可映射到公开路径。
// Put 必须按 Meta 校验长度与摘要、原子提交且不可覆盖，Open 只能按受信对象 ID 读，Delete 必须幂等。
type HGScanAssets interface {
	HGPutPrivateScanAsset(ctx context.Context, meta HGScanAssetMeta, content io.ReadSeeker) error
	HGOpenPrivateScanAsset(ctx context.Context, meta HGScanAssetMeta) (io.ReadCloser, error)
	HGDeletePrivateScanAsset(ctx context.Context, purpose, assetID string) error
}

// HGScanAssetMeta 为可信扫描服务与私有存储的内部协议；所有字段由服务或已隔离引擎派生。
type HGScanAssetMeta struct {
	AssetID string   // 随机 UUID，对象存储只接受此 ID，不使用原始文件名。
	Purpose string   // scan_source 或 scan_result；须使用独立、禁止公开访问的命名空间。
	MIME    string   // 通过字节探测或可信编码取得的输出媒体类型。
	Bytes   int64    // 已验证的实际长度，单位字节。
	SHA256  [32]byte // 实际字节的 SHA-256。
}

// HGScanAdmission 检查被批准的云端环境与已验收 Worker 能力。spec 为 nil 时仅检查上传 MIME；
// 非 nil 时检查完整作业的引擎、OCR 及配额。拒绝或故障均不得创建新对象/任务。
type HGScanAdmission func(ctx context.Context, owner string, spec *HGScanJobSpec, mime string) error

// HGScanService 编排扫描短期资产与数据库事务，不在 API 请求中解码。
type HGScanService struct {
	repo   hgScanRepository // 持久队列、租约与权威归属。
	assets HGScanAssets     // 私有对象适配器。
	admit  HGScanAdmission  // 网关开启之外的 Worker 能力和资源准入。
}

// HGNewScanService 构造可注入模块的用例，不在创建时启动清理或连接生产环境。
func HGNewScanService(db *sql.DB, assets HGScanAssets, admission HGScanAdmission) (*HGScanService, error) {
	if db == nil || assets == nil || admission == nil {
		return nil, errors.New("扫描数据库、已批准私有存储和引擎准入均须配置")
	}
	return &HGScanService{repo: hgScanRepository{db: db}, assets: assets, admit: admission}, nil
}

// HGPutScanInput 先核验本人幂等键，再预留本人输入和清理记录，写对象后才能发布。
func (s *HGScanService) HGPutScanInput(ctx context.Context, owner, id string, upload HGScanUpload) (HGScanInput, bool, error) {
	if upload.Reader == nil || upload.Bytes < 1 {
		return HGScanInput{}, false, hgerrors.HGCommonInvalidParam
	}
	if upload.Bytes > hgMaxScanInput {
		return HGScanInput{}, false, hgerrors.HGCommonBodyTooLarge
	}
	row, err := hgScanReadInput(s.repo.db.QueryRowContext(ctx, SQL.HGScanReadInputSQL, owner, id))
	if !errors.Is(err, hgerrors.HGCommonNotFound) {
		if err != nil {
			return HGScanInput{}, false, err
		}
		return row.data, false, hgCheckScanInputReplay(row, upload)
	}
	if err := s.admit(ctx, owner, nil, upload.MIME); err != nil {
		return HGScanInput{}, false, err
	}
	var used int64
	err = s.repo.db.QueryRowContext(ctx, SQL.HGScanReadUploadQuotaSQL, time.Now().UTC().Format("2006-01-02"), owner).Scan(&used)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HGScanInput{}, false, hgScanDBError(err)
	}
	if used+upload.Bytes > hgScanDailyBytes {
		return HGScanInput{}, false, hgerrors.HGCommonRateLimited
	}
	meta := HGScanAssetMeta{AssetID: uuid.NewString(), Purpose: hgScanSourcePurpose, MIME: upload.MIME, Bytes: upload.Bytes, SHA256: upload.SHA256}
	input, reserved, err := s.repo.hgReserveScanInput(ctx, owner, id, meta.AssetID, upload)
	if err != nil || !reserved {
		return input, false, err
	}
	if err = s.assets.HGPutPrivateScanAsset(ctx, meta, upload.Reader); err == nil {
		err = s.repo.hgPublishScanInput(ctx, owner, id, meta.AssetID, upload.Bytes)
	} else {
		err = hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	if err != nil {
		// 发布结果未知时只移除属于该次尝试且仍未发布的输入，原件的回收记录保持有效。
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = s.repo.db.ExecContext(cleanup, SQL.HGScanDropPendingInputSQL, meta.AssetID)
		return HGScanInput{}, false, err
	}
	return input, true, nil
}

// HGCreateScanJob 不在请求中等待计算；拒绝当前隔离 Worker 不能执行的配方。
func (s *HGScanService) HGCreateScanJob(ctx context.Context, owner, key string, spec HGScanJobSpec) (HGScanJob, bool, error) {
	if err := s.admit(ctx, owner, &spec, ""); err != nil {
		// 停止接收新作业仍应允许查询原幂等回执。
		row, lookup := hgScanReadJob(s.repo.db.QueryRowContext(ctx, SQL.HGScanReadJobRetrySQL, owner, key))
		if errors.Is(lookup, hgerrors.HGCommonNotFound) {
			return HGScanJob{}, false, err
		}
		if lookup != nil {
			return HGScanJob{}, false, lookup
		}
		_, hash, _, snapshotErr := hgScanSnapshot(spec)
		if snapshotErr != nil {
			return HGScanJob{}, false, hgerrors.Wrap(hgerrors.HGCommonInvalidParam, snapshotErr)
		}
		return row.data, false, hgCheckScanJobReplay(row, hash)
	}
	return s.repo.hgPersistJob(ctx, owner, key, spec)
}

// HGGetScanJob 只读取本人记录。取消与删除状态可查询，结果下载按独立条件失败关闭。
func (s *HGScanService) HGGetScanJob(ctx context.Context, owner, id string) (HGScanJob, error) {
	row, err := hgScanReadJob(s.repo.db.QueryRowContext(ctx, SQL.HGScanReadJobSQL, owner, id))
	if err != nil {
		return HGScanJob{}, err
	}
	if !row.data.ExpiresAt.After(time.Now()) {
		return HGScanJob{}, hgerrors.HGCommonGone
	}
	return row.data, nil
}

// HGOpenScanResult 检查本人成功状态、结果元数据及过期时间后才打开私有流。
func (s *HGScanService) HGOpenScanResult(ctx context.Context, owner, id string) (HGScanDownload, error) {
	row, err := hgScanReadJob(s.repo.db.QueryRowContext(ctx, SQL.HGScanReadJobSQL, owner, id))
	if err != nil {
		return HGScanDownload{}, err
	}
	if row.data.State == "cancelled" || row.data.State == "deleting" || row.data.State == "deleted" || !row.data.ExpiresAt.After(time.Now()) {
		return HGScanDownload{}, hgerrors.HGCommonGone
	}
	if row.data.State != "succeeded" {
		return HGScanDownload{}, hgerrors.HGCommonConflict
	}
	if !row.assetID.Valid || len(row.digest) != 32 || row.data.ResultBytes <= 0 || hgScanResultExtensions[row.data.ResultMIME] == "" {
		return HGScanDownload{}, hgerrors.HGCommonUnavailable
	}
	meta := HGScanAssetMeta{AssetID: row.assetID.String, Purpose: hgScanResultPurpose, MIME: row.data.ResultMIME, Bytes: row.data.ResultBytes}
	copy(meta.SHA256[:], row.digest)
	body, err := s.assets.HGOpenPrivateScanAsset(ctx, meta)
	if err != nil || body == nil {
		return HGScanDownload{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	// 打开对象存在外部 I/O 窗口；在首字节发出前复核这一期间是否已撤销或过期。
	current, err := hgScanReadJob(s.repo.db.QueryRowContext(ctx, SQL.HGScanReadJobSQL, owner, id))
	if err != nil {
		_ = body.Close()
		return HGScanDownload{}, err
	}
	if current.data.State != "succeeded" || current.assetID.String != meta.AssetID || !current.data.ExpiresAt.After(time.Now()) {
		_ = body.Close()
		return HGScanDownload{}, hgerrors.HGCommonGone
	}
	return HGScanDownload{MIME: meta.MIME, Bytes: meta.Bytes, SHA256: meta.SHA256, Body: body}, nil
}

// HGDeleteScanInput 撤销新访问并登记原件及关联结果的清理，不等待物理存储 I/O。
func (s *HGScanService) HGDeleteScanInput(ctx context.Context, owner, id string) (HGScanDeleteReceipt, error) {
	return s.repo.hgRevokeInput(ctx, owner, id)
}

// HGDeleteScanJob 撤销本人任务和租约；已返回客户端的 HTTP 实体无法远程撤回。
func (s *HGScanService) HGDeleteScanJob(ctx context.Context, owner, id string) (HGScanDeleteReceipt, error) {
	tx, err := s.repo.hgBegin(ctx)
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	defer tx.Rollback()
	receipt, err := hgRevokeScanJob(ctx, tx, owner, id)
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	return receipt, hgScanDBError(tx.Commit())
}

// hgStageAsset 先预登记清理，再访问外部存储；失败和提交状态未知时均不直接删对象。
func (s *HGScanService) hgStageAsset(ctx context.Context, meta HGScanAssetMeta, content io.ReadSeeker) error {
	if _, err := s.repo.db.ExecContext(ctx, SQL.HGScanStageObjectSQL, meta.AssetID, meta.Purpose, time.Now().UTC().Add(hgScanStageTTL)); err != nil {
		return hgScanDBError(err)
	}
	if err := s.assets.HGPutPrivateScanAsset(ctx, meta, content); err != nil {
		return hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	return nil
}
