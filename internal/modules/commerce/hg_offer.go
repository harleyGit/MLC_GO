package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

const hgOfferBatchLimit = 50 // 每个管理事务最多调整 50 个 SKU，剩余分批处理。

// HGOffer 是商家已审核 SKU 的即时售价与库存管理协议，不向买家返回精确库存。
type HGOffer struct {
	SKUID          string            `json:"skuId"`                    // 当前发布的稳定 SKU ID。
	Code           string            `json:"skuCode"`                  // 对应库存编码；只读。
	Specs          map[string]string `json:"specs"`                    // 最多五维的已审核显示规格。
	PriceCent      int64             `json:"priceCent"`                // 单买价，人民币分。
	GroupPriceCent *int64            `json:"groupPriceCent,omitempty"` // 可选拼单价，人民币分。
	Disabled       bool              `json:"disabled"`                 // 商家暂停该规格销售。
	OfferVersion   uint64            `json:"offerVersion"`             // 即时售价或 SKU 状态版本，0 表示尚无独立记录。
	Available      int64             `json:"available"`                // 当前可售库存，单位件。
	Reserved       int64             `json:"reserved"`                 // 当前订单预占量，单位件；仅查看。
	Sold           int64             `json:"sold"`                     // 累计售出，单位件；仅查看。
	StockVersion   uint64            `json:"stockVersion"`             // 库存锁版本，0 表示未初始化。
}

// HGOfferPage 是商家在已审核版本专用的独立价格库存表。
type HGOfferPage struct {
	ProductVersion uint64    `json:"productVersion"` // 操作时提供已读取的商品状态版本。
	Items          []HGOffer `json:"items"`          // 仅该商品，最多 500 个 SKU。
}

// HGOfferPatch 是批量编辑的一项，未提交的字段不修改。
type HGOfferPatch struct {
	SKUID          string `json:"skuId"`                    // 所选已审核 SKU 标识。
	OfferVersion   uint64 `json:"offerVersion"`             // 修改价格/状态时的原版本；0 表示尚无独立记录。
	PriceCent      *int64 `json:"priceCent,omitempty"`      // 更新售价时传人民币分；空不改价格。
	GroupPriceCent *int64 `json:"groupPriceCent,omitempty"` // 随 PriceCent 一同提交；空表示不设拼单价。
	Disabled       *bool  `json:"disabled,omitempty"`       // true 停用、false 启用、空不改状态。
	Available      *int64 `json:"available,omitempty"`      // 盘点后的可售库存，单位件；不改预占量。
	StockVersion   uint64 `json:"stockVersion,omitempty"`   // 盘点前读到的库存版本，必须大于 0。
}

// HGOfferBatch 使用版本条件防止重复改价、重复盘点或覆盖并发预占。
type HGOfferBatch struct {
	ProductID       string         `json:"productId"`       // 当前会话本人店铺的商品 ID。
	ExpectedVersion uint64         `json:"expectedVersion"` // 从已审核 SKU 表读取的商品写版本。
	Reason          string         `json:"reason"`          // 盘点时必须提交的短原因，出现在库存审计记录。
	Items           []HGOfferPatch `json:"items"`           // 1–50 个不同 SKU；有任一冲突则全部回滚。
}

type hgOfferReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func hgReadOffers(ctx context.Context, db hgOfferReader, product string, version uint64) ([]HGOffer, error) {
	rows, err := db.QueryContext(ctx, q.HGCommerceOffersSQL, product, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGOffer, 0, 16)
	for rows.Next() {
		if len(items) == hgMaxSKUs {
			return nil, ErrHGConflict
		}
		var item HGOffer
		var specs []byte
		if err = rows.Scan(&item.SKUID, &item.Code, &specs, &item.PriceCent, &item.GroupPriceCent, &item.Disabled, &item.OfferVersion, &item.Available, &item.Reserved, &item.Sold, &item.StockVersion); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(specs, &item.Specs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// HGOffers 返回店铺本人商品的当前价格库存；待审 SKU 不在此入口提前生效。
func (s *HGService) HGOffers(ctx context.Context, user, product string) (HGOfferPage, error) {
	if user == "" || !hgID(product) {
		return HGOfferPage{}, ErrHGInvalid
	}
	p, err := hgOwnerState(s.repo.db.QueryRowContext(ctx, q.HGCommerceOwnerSQL, product, user), product)
	if err != nil {
		return HGOfferPage{}, err
	}
	if p.PublishedVersion == 0 || hgFrozenSale(p.SaleStatus) {
		return HGOfferPage{}, ErrHGConflict
	}
	items, err := hgReadOffers(ctx, s.repo.db, product, p.PublishedVersion)
	return HGOfferPage{ProductVersion: p.Version, Items: items}, err
}

func hgValidOfferBatch(req HGOfferBatch) bool {
	if !hgID(req.ProductID) || req.ExpectedVersion == 0 || len(req.Items) < 1 || len(req.Items) > hgOfferBatchLimit || !hgText(req.Reason, 128, false) {
		return false
	}
	ids := make(map[string]bool, len(req.Items))
	for _, item := range req.Items {
		if !hgID(item.SKUID) || ids[item.SKUID] || (item.PriceCent == nil && item.Disabled == nil && item.Available == nil) ||
			(item.PriceCent != nil && (*item.PriceCent < 1 || *item.PriceCent > 1000000000)) ||
			(item.GroupPriceCent != nil && (item.PriceCent == nil || *item.GroupPriceCent < 1 || *item.GroupPriceCent > *item.PriceCent)) ||
			(item.Available != nil && (item.StockVersion == 0 || *item.Available < 0 || *item.Available > 100000 || req.Reason == "")) {
			return false
		}
		ids[item.SKUID] = true
	}
	return true
}

// HGBatchOffers 更新独立报价和库存；商品锁后使用固定 SKU 编码顺序，所有变更和库存审计同事务。
func (s *HGService) HGBatchOffers(ctx context.Context, user string, req HGOfferBatch) error {
	if user == "" || !hgValidOfferBatch(req) {
		return ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerLockSQL, req.ProductID, user), req.ProductID)
	if err != nil {
		return err
	}
	if p.Version != req.ExpectedVersion || p.PublishedVersion == 0 || hgFrozenSale(p.SaleStatus) {
		return ErrHGConflict
	}
	_, kind, _, err := hgReadVersionTemplate(ctx, tx, p.ProductID, p.PublishedVersion, p.CategoryID)
	if err != nil {
		return err
	}
	items, err := hgReadOffers(ctx, tx, p.ProductID, p.PublishedVersion)
	if err != nil {
		return err
	}
	current := make(map[string]HGOffer, len(items))
	for _, item := range items {
		current[item.SKUID] = item
	}
	patches := append([]HGOfferPatch(nil), req.Items...)
	slices.SortFunc(patches, func(a, b HGOfferPatch) int { return strings.Compare(current[a.SKUID].Code, current[b.SKUID].Code) })
	changedOffer := false
	for _, patch := range patches {
		item, found := current[patch.SKUID]
		if !found {
			return ErrHGConflict
		}
		if patch.Disabled != nil || patch.PriceCent != nil {
			if patch.OfferVersion != item.OfferVersion || (kind == HGMembershipCard && patch.GroupPriceCent != nil) {
				return ErrHGConflict
			}
			if patch.Disabled != nil {
				item.Disabled = *patch.Disabled
			}
			if patch.PriceCent != nil {
				item.PriceCent, item.GroupPriceCent = *patch.PriceCent, patch.GroupPriceCent
			}
			if item.OfferVersion == 0 {
				_, err = tx.ExecContext(ctx, q.HGCommerceOfferInsertSQL, p.ProductID, item.Code, item.PriceCent, item.GroupPriceCent, item.Disabled)
			} else {
				err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceOfferUpdateSQL, item.PriceCent, item.GroupPriceCent, item.Disabled, p.ProductID, item.Code, item.OfferVersion))
			}
			if err != nil {
				return hgDBError(err)
			}
			changedOffer = true
		}
		if patch.Available != nil {
			if patch.StockVersion != item.StockVersion {
				return ErrHGConflict
			}
			delta := *patch.Available - item.Available
			if delta == 0 {
				continue
			}
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceStockAdjustSQL, delta, p.ProductID, item.Code, item.StockVersion, delta, delta)); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, q.HGCommerceStockAuditSQL, util.GenerateBusinessID("CSTK"), user, p.ProductID, item.Code, delta, item.Available, *patch.Available, item.StockVersion, req.Reason); err != nil {
				return err
			}
		}
	}
	if changedOffer {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceOfferVersionSQL, p.ProductID, p.Version)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, q.HGCommerceProjectionRefreshSQL, p.ProductID); err != nil {
			return err
		}
		if err = s.repo.hgPublishCatalogEvent(ctx, tx, p.ProductID, p.Version+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}
