package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// HGSpecBackfillCursor 保存最后一个成功处理的版本；从零值开始，失败后可原样续跑。
type HGSpecBackfillCursor struct {
	ProductID      string // 商品业务 ID；空表示未开始。
	ContentVersion uint64 // 商品内容版本，与商品 ID 共同按版本主键前进。
}

// HGBackfillProductSpecValues 分批为已有结构化 SKU 补齐实例关联，每次提交一个版本，不改写旧 SKU。
func HGBackfillProductSpecValues(ctx context.Context, db *sql.DB, after HGSpecBackfillCursor, limit int) (HGSpecBackfillCursor, int, bool, error) {
	if limit < 1 || limit > 100 || (after.ProductID == "") != (after.ContentVersion == 0) ||
		(after.ProductID != "" && !hgID(after.ProductID)) {
		return after, 0, false, ErrHGInvalid
	}
	type hgSpecBackfillVersion struct {
		HGSpecBackfillCursor      // 该版本的批处理游标。
		structured           bool // false 为旧展示键值协议，无法推断对应属性实例。
	}
	rows, err := db.QueryContext(ctx, q.HGCommerceSpecBackfillPageSQL, after.ProductID, after.ProductID, after.ContentVersion, limit+1)
	if err != nil {
		return after, 0, false, err
	}
	defer rows.Close()
	versions := make([]hgSpecBackfillVersion, 0, limit+1)
	for rows.Next() {
		var version hgSpecBackfillVersion
		if err = rows.Scan(&version.ProductID, &version.ContentVersion, &version.structured); err != nil {
			return after, 0, false, err
		}
		versions = append(versions, version)
	}
	if err = rows.Err(); err != nil {
		return after, 0, false, err
	}
	// 关闭扫描结果后再开始单版本事务，整个批次只需占用一个连接。
	if err = rows.Close(); err != nil {
		return after, 0, false, err
	}
	total := min(limit, len(versions))
	for i, version := range versions[:total] {
		if version.structured {
			if err = hgBackfillOneSpecVersion(ctx, db, version.HGSpecBackfillCursor); err != nil {
				return after, i, false, fmt.Errorf("回填商品 %s 的内容版本 %d: %w", version.ProductID, version.ContentVersion, err)
			}
		}
		after = version.HGSpecBackfillCursor
	}
	return after, total, len(versions) <= limit, nil
}

func hgBackfillOneSpecVersion(ctx context.Context, db *sql.DB, cursor HGSpecBackfillCursor) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id uint64
	if err = tx.QueryRowContext(ctx, q.HGCommerceSpecBackfillProductLockSQL, cursor.ProductID).Scan(&id); err != nil {
		return err
	}
	var category, kind string
	var templateVersion uint32
	var rawCustom, rawPresentation []byte
	var materialized bool
	err = tx.QueryRowContext(ctx, q.HGCommerceSpecBackfillVersionSQL, cursor.ProductID, cursor.ContentVersion).
		Scan(&category, &kind, &templateVersion, &rawCustom, &rawPresentation, &materialized)
	if err != nil || materialized {
		return err
	}
	rows, previous, err := hgReadSKUsForSpecBackfill(ctx, tx, cursor)
	if err != nil || len(rows) == 0 {
		return err
	}
	template, err := hgReadTemplate(ctx, tx, category, kind, templateVersion, false)
	if err != nil {
		return err
	}
	var custom *HGCustomSpecConfig
	var presentation *HGProductPresentation
	if len(rawCustom) != 0 {
		if err = json.Unmarshal(rawCustom, &custom); err != nil {
			return err
		}
	}
	if len(rawPresentation) != 0 {
		if err = json.Unmarshal(rawPresentation, &presentation); err != nil {
			return err
		}
	}
	values, err := hgResolveSKUInstances(cursor.ProductID, template, custom, presentation, rows)
	if err != nil {
		return err
	}
	var bindings []hgSKUIdentity
	for i, row := range rows {
		switch previous[i] {
		case row.MatchHash:
		case "":
			bindings = append(bindings, hgSKUIdentity{ID: row.ID, MatchHash: row.MatchHash})
		default:
			return errors.New("历史 SKU 已关联到不同的规格组合")
		}
	}
	if err = hgBindSKUInstanceHashes(ctx, tx, cursor.ProductID, bindings); err != nil {
		return err
	}
	if err = hgWriteSKUInstanceSnapshots(ctx, tx, cursor.ProductID, cursor.ContentVersion, values, rows); err != nil {
		return err
	}
	return tx.Commit()
}

func hgReadSKUsForSpecBackfill(ctx context.Context, tx *sql.Tx, cursor HGSpecBackfillCursor) ([]hgSKURevision, []string, error) {
	rows, err := tx.QueryContext(ctx, q.HGCommerceSpecBackfillSKUsSQL, cursor.ProductID, cursor.ContentVersion)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var revisions []hgSKURevision
	var previous []string
	for rows.Next() {
		if len(revisions) >= hgMaxSKUs {
			return nil, nil, ErrHGConflict
		}
		var revision hgSKURevision
		var labels, pairs []byte
		var existing, matchHash sql.NullString
		if err = rows.Scan(&revision.ID, &labels, &pairs, &existing, &matchHash); err != nil {
			return nil, nil, err
		}
		if len(pairs) == 0 || !existing.Valid {
			return nil, nil, errors.New("结构化历史 SKU 缺少原始规格或稳定身份记录")
		}
		if err = json.Unmarshal(pairs, &revision.Pairs); err != nil {
			return nil, nil, err
		}
		if err = json.Unmarshal(labels, &revision.Specs); err != nil {
			return nil, nil, err
		}
		revisions, previous = append(revisions, revision), append(previous, matchHash.String)
	}
	return revisions, previous, rows.Err()
}
