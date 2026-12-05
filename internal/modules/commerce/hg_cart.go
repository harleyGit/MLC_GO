package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const hgCartLimit = 50 // 每个买家最多 50 款，不按修改时间形成无限列表。

// HGCartRequest 是本人购物车写协议；同 SKU 设置绝对件数，0 表示移除。
type HGCartRequest struct {
	ProductID    string `json:"productId"`              // 已发布商品 ID；移除允许使用已下架商品。
	SKUID        string `json:"skuId"`                  // 商品 SKU 业务 ID。
	Quantity     uint32 `json:"quantity"`               // 1–10 件，会员 SKU 1 件，0 移除。
	KeepExisting bool   `json:"keepExisting,omitempty"` // 从商品页添加时若已存在则保留原件数。
}

// HGCartItem 返回本人购物车与线上商品可售摘要，价格仅供参考。
type HGCartItem struct {
	HGCartRequest
	Title       string            `json:"title"`       // 当前商品名称；商品下架时为空。
	ProductType string            `json:"productType"` // PHYSICAL、MEMBERSHIP_CARD 或商品不可用时为空。
	Specs       map[string]string `json:"specs"`       // 当前 SKU 规格名称与标签。
	PriceCent   int64             `json:"priceCent"`   // 参考单价，人民币分；失效商品为 0。
	Available   bool              `json:"available"`   // 当前可用性，不能代替下单重新校验。
}

// HGCart 可跨浏览器恢复本人购物车，不返回其他用户字段。
func (s *HGService) HGCart(ctx context.Context, user string) ([]HGCartItem, error) {
	if user == "" {
		return nil, ErrHGForbidden
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceCartListSQL, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGCartItem, 0, 12)
	for rows.Next() {
		if len(items) >= hgCartLimit {
			return nil, ErrHGConflict
		}
		var item HGCartItem
		var raw []byte
		if err = rows.Scan(&item.ProductID, &item.SKUID, &item.Quantity, &item.Title, &item.ProductType, &raw, &item.PriceCent, &item.Available); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &item.Specs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// HGSetCart 幂等设置 SKU 数量；不锁商品库存、不创建支付订单。
func (s *HGService) HGSetCart(ctx context.Context, user string, req HGCartRequest) error {
	if user == "" || !hgID(req.ProductID) || !hgID(req.SKUID) || req.Quantity > 10 || (req.Quantity == 0 && req.KeepExisting) {
		return ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = hgLockBuyer(ctx, tx, user); err != nil {
		return err
	}
	if req.Quantity == 0 {
		if _, err = tx.ExecContext(ctx, q.HGCommerceCartRemoveSQL, user, req.ProductID, req.SKUID); err != nil {
			return err
		}
		return tx.Commit()
	}
	var merchant, productType string
	if err = tx.QueryRowContext(ctx, q.HGCommerceCartEligibleSQL, req.SKUID, req.ProductID).Scan(&merchant, &productType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return hgerrors.New(hgerrors.HGMallSKUNotFound)
		}
		return err
	}
	if productType == HGMembershipCard && req.Quantity != 1 {
		return hgMembershipError()
	}
	var own int
	err = tx.QueryRowContext(ctx, q.HGCommerceOrderBuyerMerchantSQL, merchant, user).Scan(&own)
	if err == nil {
		return ErrHGForbidden
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var exists int
	err = tx.QueryRowContext(ctx, q.HGCommerceCartOneSQL, user, req.ProductID, req.SKUID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		var total int
		if err = tx.QueryRowContext(ctx, q.HGCommerceCartCountSQL, user).Scan(&total); err != nil {
			return err
		}
		if total >= hgCartLimit {
			return ErrHGConflict
		}
	} else if err != nil {
		return err
	} else if req.KeepExisting {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceCartUpsertSQL, user, req.ProductID, req.SKUID, req.Quantity); err != nil {
		return err
	}
	return tx.Commit()
}
