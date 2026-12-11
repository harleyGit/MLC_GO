package commerce

import (
	commerceevents "MLC_GO/internal/events/commerce"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgpermission "MLC_GO/internal/pkg/permission"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
)

// HGAdminCategoryPage 是既有类目管理的游标视图，包含受监管和只导航的节点。
type HGAdminCategoryPage struct {
	List       []HGCategory `json:"list"`       // 当前页，最多 200 条启用节点。
	NextCursor string       `json:"nextCursor"` // 下一页的起点，空表示读完。
}

// HGAdminCategoryPage 读取管理视图；普通浏览仍不返回资质治理状态。
func (s *HGService) HGAdminCategoryPage(ctx context.Context, actor, after string) (HGAdminCategoryPage, error) {
	if err := s.hgAdminCategoryReadAllowed(ctx, actor); err != nil {
		return HGAdminCategoryPage{}, err
	}
	if after != "" && !hgID(after) {
		return HGAdminCategoryPage{}, ErrHGCategoryIDInvalid
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceAdminCategoryPageSQL, after)
	if err != nil {
		return HGAdminCategoryPage{}, err
	}
	defer rows.Close()
	out := HGAdminCategoryPage{List: make([]HGCategory, 0, 200)}
	for rows.Next() {
		if len(out.List) == 200 {
			out.NextCursor = out.List[199].ID
			break
		}
		var item HGCategory
		var parent sql.NullString
		var publishable bool
		if err = rows.Scan(&item.ID, &item.Name, &parent, &item.Depth, &item.ImageURL, &item.Regulated, &publishable); err != nil {
			return HGAdminCategoryPage{}, err
		}
		item.ParentID, item.NavigationOnly = parent.String, !publishable
		out.List = append(out.List, item)
	}
	return out, rows.Err()
}

// hgAdminCategoryReadAllowed 为模板运营开放类目导航；新能力不用于类目和经营名单写入。
func (s *HGService) hgAdminCategoryReadAllowed(ctx context.Context, actor string) error {
	err := s.hgReviewAllowed(ctx, actor)
	if errors.Is(err, ErrHGForbidden) {
		return s.hgAttributeAccess(ctx, actor, hgpermission.HGMallTemplateRead)
	}
	return err
}

// HGShopCategoryPolicy 是平台维护的已批准店铺的 CNY 类目准入协议。
type HGShopCategoryPolicy struct {
	MerchantID  string   `json:"merchantId"`  // 目标商家业务 ID，不是任意用户 ID。
	Version     uint32   `json:"version"`     // 读取到的并发版本；首次为 0，保存必须匹配。
	CategoryIDs []string `json:"categoryIds"` // null 兼容原准入；[] 禁止发布；否则限所列普通末级类目。
}

func hgReadShopCategoryPolicy(ctx context.Context, db hgTemplateQuerier, shop string, lock bool) (HGShopCategoryPolicy, error) {
	out := HGShopCategoryPolicy{MerchantID: shop}
	query := q.HGCommerceShopCategoryPolicySQL
	if lock {
		query = q.HGCommerceShopCategoryPolicyLockSQL
	}
	var raw []byte
	if err := db.QueryRowContext(ctx, query, shop).Scan(&out.Version, &raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, hgerrors.New(hgerrors.HGCommonNotFound)
		}
		return out, err
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &out.CategoryIDs); err != nil {
			return out, err
		}
	}
	return out, nil
}

// HGShopCategoryPolicy 仅供有商城审核能力的活动管理员；写名单不撤下原在售商品或改变订单。
func (s *HGService) HGShopCategoryPolicy(ctx context.Context, actor string, input HGShopCategoryPolicy, write bool) (HGShopCategoryPolicy, error) {
	if err := s.hgReviewAllowed(ctx, actor); err != nil {
		return HGShopCategoryPolicy{}, err
	}
	if !hgID(input.MerchantID) || len(input.CategoryIDs) > 200 {
		return HGShopCategoryPolicy{}, ErrHGInvalid
	}
	if !write {
		return hgReadShopCategoryPolicy(ctx, s.repo.db, input.MerchantID, false)
	}
	ids := slices.Clone(input.CategoryIDs)
	slices.Sort(ids)
	for i, id := range ids {
		if !hgID(id) || id == hgMallCoinCategoryID || (i > 0 && ids[i-1] == id) {
			return HGShopCategoryPolicy{}, ErrHGCategoryNotAllowed
		}
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return HGShopCategoryPolicy{}, err
	}
	defer tx.Rollback()
	old, err := hgReadShopCategoryPolicy(ctx, tx, input.MerchantID, true)
	if err != nil {
		return old, err
	}
	same := (ids == nil) == (old.CategoryIDs == nil) && slices.Equal(ids, old.CategoryIDs)
	if same && (input.Version == old.Version || (old.Version > 0 && input.Version == old.Version-1)) {
		return old, nil // 超时后一致正文重放不重复加版本或审计。
	}
	if old.Version != input.Version || old.Version == math.MaxUint32 {
		return old, ErrHGConflict
	}
	var raw any
	if ids != nil {
		encoded, _ := json.Marshal(ids)
		if len(ids) > 0 {
			var valid int
			if err = tx.QueryRowContext(ctx, q.HGCommerceShopCategoryCountSQL, encoded).Scan(&valid); err != nil {
				return old, err
			}
			if valid != len(ids) {
				return old, ErrHGCategoryNotAllowed
			}
		}
		raw = encoded
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceShopCategorySaveSQL, raw, old.MerchantID, old.Version)); err != nil {
		return old, err
	}
	input.CategoryIDs, input.Version = ids, old.Version+1
	if err = s.repo.hgCommerceAdminAudit(ctx, tx, actor, commerceevents.HGShopCategoriesEvent, input.MerchantID,
		map[string]any{"before": old.CategoryIDs, "after": ids, "version": input.Version}); err != nil {
		return old, err
	}
	return input, tx.Commit()
}
