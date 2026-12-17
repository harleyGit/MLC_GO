package documentscan

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	hgScanSourcePurpose = "scan_source" // 仅用于私有原件。
	hgScanResultPurpose = "scan_result" // 仅用于私有结果。
	hgScanInputJobLimit = 64            // 控制单原件删除时的锁和级联作业数。
)

type hgScanRepository struct {
	db *sql.DB // 复用主服务数据库连接池，用 Read Committed 行级事务。
}

type hgScanRow interface {
	Scan(...any) error
}

type hgScanInputRow struct {
	data    HGScanInput    // 可返回的输入基础元数据。
	assetID sql.NullString // 私有资产 ID，撤销后为空。
	state   string         // ready 或 deleting。
}

type hgScanJobRow struct {
	data    HGScanJob      // 公开状态回执，读取层会隐藏非成功结果字段。
	assetID sql.NullString // 私有结果资产 ID，未成功或已撤销为空。
	digest  []byte         // result_sha256 原始字节，用于返回下载头。
	hash    []byte         // request_hash 原始字节，仅用于验证幂等。
}

func hgScanReadInput(row hgScanRow) (hgScanInputRow, error) {
	var input hgScanInputRow
	var digest []byte
	err := row.Scan(&input.data.InputID, &input.assetID, &digest, &input.data.MIME,
		&input.data.Bytes, &input.state, &input.data.ExpiresAt)
	input.data.SHA256 = hex.EncodeToString(digest)
	return input, hgScanDBError(err)
}

func hgScanReadJob(row hgScanRow) (hgScanJobRow, error) {
	var job hgScanJobRow
	var mime, errorKey sql.NullString
	var size, failed sql.NullInt64
	err := row.Scan(&job.data.JobID, &job.data.Operation, &job.data.State, &job.data.Progress, &job.data.ExpiresAt,
		&job.assetID, &mime, &size, &job.digest, &errorKey, &failed, &job.hash)
	if job.data.State == "succeeded" {
		job.data.ResultMIME, job.data.ResultBytes, job.data.ResultSHA256 = mime.String, size.Int64, hex.EncodeToString(job.digest)
	}
	if job.data.State == "failed" {
		job.data.ErrorKey, job.data.FailedPage = errorKey.String, uint8(failed.Int64)
	}
	return job, hgScanDBError(err)
}

func hgScanDBError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return hgerrors.HGCommonNotFound
	}
	if err != nil {
		return hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	return nil
}

func hgScanOne(result sql.Result, err error) error {
	if err != nil {
		return hgScanDBError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return hgScanDBError(err)
	}
	if n != 1 {
		return hgerrors.HGCommonConflict
	}
	return nil
}

func (r hgScanRepository) hgBegin(ctx context.Context) (*sql.Tx, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	return tx, hgScanDBError(err)
}

// hgPersistInput 在原件私有对象写完后收口。提交状态未知时保留预登记；重试以本人输入 ID 查权威状态。
func (r hgScanRepository) hgPersistInput(ctx context.Context, owner, id, asset string, upload HGScanUpload) (HGScanInput, bool, error) {
	tx, err := r.hgBegin(ctx)
	if err != nil {
		return HGScanInput{}, false, err
	}
	defer tx.Rollback()
	expires := time.Now().UTC().Add(hgScanTTL).Truncate(time.Millisecond)
	if _, err := tx.ExecContext(ctx, SQL.HGScanInsertInputSQL, owner, id, asset, upload.SHA256[:], upload.MIME, upload.Bytes, expires); err != nil {
		return HGScanInput{}, false, hgScanDBError(err)
	}
	row, err := hgScanReadInput(tx.QueryRowContext(ctx, SQL.HGScanLockInputSQL, owner, id))
	if err != nil {
		return HGScanInput{}, false, err
	}
	if err := hgCheckScanInputReplay(row, upload); err != nil {
		return HGScanInput{}, false, err
	}
	created := row.assetID.String == asset
	if created {
		if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanCommitObjectSQL, asset, hgScanSourcePurpose)); err != nil {
			return HGScanInput{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return HGScanInput{}, false, hgScanDBError(err)
	}
	return row.data, created, nil
}

func hgCheckScanInputReplay(row hgScanInputRow, upload HGScanUpload) error {
	if row.state != "ready" || !row.assetID.Valid || !row.data.ExpiresAt.After(time.Now()) {
		return hgerrors.HGCommonGone
	}
	if row.data.SHA256 != hex.EncodeToString(upload.SHA256[:]) || row.data.Bytes != upload.Bytes {
		return hgerrors.HGCommonIdempotencyConflict
	}
	return nil
}

// hgPersistJob 先读幂等记录，再在事务内顺序锁定本人输入。已存在的任务从唯一索引读回，防止并发重复建任务。
func (r hgScanRepository) hgPersistJob(ctx context.Context, owner, key string, spec HGScanJobSpec) (HGScanJob, bool, error) {
	snapshot, hash, inputs, err := hgScanSnapshot(spec)
	if err != nil {
		return HGScanJob{}, false, hgerrors.Wrap(hgerrors.HGCommonInvalidParam, err)
	}
	row, err := hgScanReadJob(r.db.QueryRowContext(ctx, SQL.HGScanReadJobRetrySQL, owner, key))
	if !errors.Is(err, hgerrors.HGCommonNotFound) {
		if err != nil {
			return HGScanJob{}, false, err
		}
		return row.data, false, hgCheckScanJobReplay(row, hash)
	}
	tx, err := r.hgBegin(ctx)
	if err != nil {
		return HGScanJob{}, false, err
	}
	defer tx.Rollback()
	expiry, err := hgLockScanJobInputs(ctx, tx, owner, inputs)
	if err != nil {
		return HGScanJob{}, false, err
	}
	// 排队等锁期间同键可能已经提交；这类重放不消耗输入引用额度。
	row, err = hgScanReadJob(tx.QueryRowContext(ctx, SQL.HGScanReadJobRetrySQL, owner, key))
	if !errors.Is(err, hgerrors.HGCommonNotFound) {
		if err != nil {
			return HGScanJob{}, false, err
		}
		return row.data, false, hgCheckScanJobReplay(row, hash)
	}
	for _, input := range inputs {
		refs, err := hgScanDependentJobs(ctx, tx, owner, input)
		if err != nil {
			return HGScanJob{}, false, err
		}
		if len(refs) >= hgScanInputJobLimit {
			return HGScanJob{}, false, hgerrors.HGCommonRateLimited
		}
	}
	jobID := uuid.NewString()
	if _, err := tx.ExecContext(ctx, SQL.HGScanInsertJobSQL, jobID, owner, key, hash[:], snapshot, spec.Operation, spec.Pipeline, expiry); err != nil {
		return HGScanJob{}, false, hgScanDBError(err)
	}
	row, err = hgScanReadJob(tx.QueryRowContext(ctx, SQL.HGScanLockJobRetrySQL, owner, key))
	if err != nil {
		return HGScanJob{}, false, err
	}
	if err := hgCheckScanJobReplay(row, hash); err != nil {
		return HGScanJob{}, false, err
	}
	created := row.data.JobID == jobID
	if created {
		for _, input := range inputs {
			if _, err := tx.ExecContext(ctx, SQL.HGScanJobRefsSQL, owner, jobID, input); err != nil {
				return HGScanJob{}, false, hgScanDBError(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return HGScanJob{}, false, hgScanDBError(err)
	}
	return row.data, created, nil
}

func hgLockScanJobInputs(ctx context.Context, tx *sql.Tx, owner string, inputs []string) (time.Time, error) {
	now := time.Now().UTC()
	expiry := now.Add(hgScanTTL)
	var size int64
	for _, id := range inputs {
		input, err := hgScanReadInput(tx.QueryRowContext(ctx, SQL.HGScanLockInputSQL, owner, id))
		if err != nil {
			return time.Time{}, err
		}
		if input.state != "ready" || !input.assetID.Valid || !input.data.ExpiresAt.After(now.Add(2*time.Minute)) {
			return time.Time{}, hgerrors.HGCommonGone
		}
		if input.data.ExpiresAt.Before(expiry) {
			expiry = input.data.ExpiresAt
		}
		size += input.data.Bytes
		if size > hgMaxScanTotalInput {
			return time.Time{}, hgerrors.HGCommonBodyTooLarge
		}
	}
	return expiry.Truncate(time.Millisecond), nil
}

func hgCheckScanJobReplay(row hgScanJobRow, hash [32]byte) error {
	if !bytes.Equal(row.hash, hash[:]) {
		return hgerrors.HGCommonIdempotencyConflict
	}
	if row.data.State == "deleting" || row.data.State == "deleted" || row.data.State == "cancelled" || !row.data.ExpiresAt.After(time.Now()) {
		return hgerrors.HGCommonGone
	}
	return nil
}

func hgScanDependentJobs(ctx context.Context, tx *sql.Tx, owner, id string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, SQL.HGScanDependentJobsSQL, owner, id)
	if err != nil {
		return nil, hgScanDBError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var job string
		if err = rows.Scan(&job); err != nil {
			return nil, hgScanDBError(err)
		}
		ids = append(ids, job)
	}
	return ids, hgScanDBError(rows.Err())
}

// hgRevokeInput 撤销本人原件和全部关联作业。锁序先输入后作业（作业按 UUID 排序），清理和访问撤销同一事务提交。
func (r hgScanRepository) hgRevokeInput(ctx context.Context, owner, id string) (HGScanDeleteReceipt, error) {
	tx, err := r.hgBegin(ctx)
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	defer tx.Rollback()
	row, err := hgScanReadInput(tx.QueryRowContext(ctx, SQL.HGScanLockInputSQL, owner, id))
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	if row.state != "ready" {
		return HGScanDeleteReceipt{State: row.state}, nil
	}
	jobs, err := hgScanDependentJobs(ctx, tx, owner, id)
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	if len(jobs) > hgScanInputJobLimit || !row.assetID.Valid {
		return HGScanDeleteReceipt{}, hgerrors.HGCommonInternalError
	}
	for _, jobID := range jobs {
		if _, err := hgRevokeScanJob(ctx, tx, owner, jobID); err != nil {
			return HGScanDeleteReceipt{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, SQL.HGScanRevokeObjectSQL, row.assetID.String, hgScanSourcePurpose); err != nil {
		return HGScanDeleteReceipt{}, hgScanDBError(err)
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanRevokeInputSQL, owner, id)); err != nil {
		return HGScanDeleteReceipt{}, err
	}
	return HGScanDeleteReceipt{State: "deleting"}, hgScanDBError(tx.Commit())
}

// hgRevokeScanJob 同时让运行租约失效。重复删除返回原状态，不重复建清理任务。
func hgRevokeScanJob(ctx context.Context, tx *sql.Tx, owner, id string) (HGScanDeleteReceipt, error) {
	row, err := hgScanReadJob(tx.QueryRowContext(ctx, SQL.HGScanLockJobSQL, owner, id))
	if err != nil {
		return HGScanDeleteReceipt{}, err
	}
	state := row.data.State
	if state == "deleting" || state == "cancelled" || state == "deleted" {
		return HGScanDeleteReceipt{State: state}, nil
	}
	state = "cancelled"
	if row.assetID.Valid {
		state = "deleting"
		if _, err := tx.ExecContext(ctx, SQL.HGScanRevokeObjectSQL, row.assetID.String, hgScanResultPurpose); err != nil {
			return HGScanDeleteReceipt{}, hgScanDBError(err)
		}
	}
	if err := hgScanOne(tx.ExecContext(ctx, SQL.HGScanRevokeJobSQL, state, owner, id)); err != nil {
		return HGScanDeleteReceipt{}, err
	}
	return HGScanDeleteReceipt{State: state}, nil
}
