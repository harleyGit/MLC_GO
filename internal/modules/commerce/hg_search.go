package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	resp "MLC_GO/internal/response"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
)

// HGSpecFilter 是买家按类目筛选的公开字段，不返回模板草稿、默认值或内部校验配置。
type HGSpecFilter struct {
	AttributeID string              `json:"attributeId"` // 已发布模板的稳定销售属性 ID。
	Name        string              `json:"name"`        // 面向买家的显示名称。
	Options     []HGAttributeOption `json:"options"`     // 平台标准值；商家自定义值只在单商品选择器展示。
}

// HGSpecFilterSet 按商品类型区分同一类目下的筛选维度。
type HGSpecFilterSet struct {
	ProductType string         `json:"productType"` // PHYSICAL 或 MEMBERSHIP_CARD。
	Fields      []HGSpecFilter `json:"fields"`      // 最多五个标记为可筛选的销售维度。
}

// HGSpecFilters 只对普通可用叶子类目公开已发布的筛选值；父类目保留普通列表。
func (s *HGService) HGSpecFilters(ctx context.Context, category string) ([]HGSpecFilterSet, error) {
	if !hgID(category) {
		return nil, ErrHGCategoryIDInvalid
	}
	sets := make([]HGSpecFilterSet, 0, 2)
	if category == hgMallCoinCategoryID {
		return sets, nil
	}
	var leaf string
	err := s.repo.db.QueryRowContext(ctx, q.HGCommerceTemplateLeafSQL, category).Scan(&leaf)
	if errors.Is(err, sql.ErrNoRows) {
		return sets, nil
	}
	if err != nil {
		return nil, err
	}
	for _, kind := range []string{HGPhysical, HGMembershipCard} {
		template, err := hgReadTemplate(ctx, s.repo.db, category, kind, 0, false)
		if errors.Is(err, ErrHGTemplateInvalid) {
			continue // 当前类型没有已发布模板。
		}
		if err != nil {
			return nil, err
		}
		set := HGSpecFilterSet{ProductType: kind}
		for _, attr := range template.Attributes {
			if attr.Kind == "sale" && attr.Filterable && len(attr.Options) > 0 {
				set.Fields = append(set.Fields, HGSpecFilter{AttributeID: attr.ID, Name: attr.Name, Options: attr.Options})
			}
		}
		if len(set.Fields) > 0 {
			sets = append(sets, set)
		}
	}
	return sets, nil
}

func hgParseSearchPairs(raw string) ([]HGSpecPair, error) {
	if len(raw) < 3 || len(raw) > hgMaxSaleDimensions*66 {
		return nil, ErrHGAttributeInvalid
	}
	pairs := make([]HGSpecPair, 0, hgMaxSaleDimensions)
	seen := make(map[string]bool, hgMaxSaleDimensions)
	for token := range strings.SplitSeq(raw, ",") {
		id, value, ok := strings.Cut(token, "=")
		if !ok || len(pairs) == hgMaxSaleDimensions || len(id) > 32 || len(value) > 32 || !hgID(id) || !hgID(value) || seen[id] {
			return nil, ErrHGAttributeInvalid
		}
		seen[id] = true
		pairs = append(pairs, HGSpecPair{AttributeID: id, ValueID: value})
	}
	return pairs, nil
}

// HGSearchProducts 仅接受平台已公开的筛选维度，匹配 SKU 必须来自同一已发布内容版本。
func (s *HGService) HGSearchProducts(ctx context.Context, category, kind, cursor, raw string) (HGPage, error) {
	if !hgProductType(kind) {
		return HGPage{}, ErrHGTemplateInvalid
	}
	pairs, err := hgParseSearchPairs(raw)
	if err != nil {
		return HGPage{}, err
	}
	after, err := hgCursor(cursor)
	if err != nil {
		return HGPage{}, err
	}
	sets, err := s.HGSpecFilters(ctx, category)
	if err != nil {
		return HGPage{}, err
	}
	byType := slices.IndexFunc(sets, func(set HGSpecFilterSet) bool { return set.ProductType == kind })
	if byType < 0 {
		return HGPage{}, ErrHGAttributeInvalid
	}
	for _, pair := range pairs {
		if !slices.ContainsFunc(sets[byType].Fields, func(filter HGSpecFilter) bool {
			return filter.AttributeID == pair.AttributeID && slices.ContainsFunc(filter.Options, func(option HGAttributeOption) bool {
				return option.ID == pair.ValueID
			})
		}) {
			return HGPage{}, ErrHGAttributeInvalid
		}
	}
	encoded, err := json.Marshal(pairs)
	if err != nil {
		return HGPage{}, err
	}
	return s.repo.hgSearchPage(ctx, kind, category, after, encoded)
}

func (r *HGRepository) hgSearchPage(ctx context.Context, kind, category string, after uint64, pairs []byte) (HGPage, error) {
	rows, err := r.db.QueryContext(ctx, q.HGCommerceSearchPageSQL, kind, category, after, string(pairs))
	if err != nil {
		return HGPage{}, err
	}
	defer rows.Close()
	window := make([]HGProduct, 0, 21)
	for rows.Next() {
		item, err := hgScanPage(rows, true, true)
		if err != nil {
			return HGPage{}, err
		}
		window = append(window, item)
	}
	if err = rows.Err(); err != nil {
		return HGPage{}, err
	}
	page := hgPage(window)
	page.List = slices.DeleteFunc(page.List, func(item HGProduct) bool { return item.MatchedSKUID == "" })
	for i := range page.List {
		page.List[i].AuditStatus = "APPROVED"
		page.List[i].DraftVersion = page.List[i].PublishedVersion
	}
	return page, nil
}

// HGProductSpecFilters 返回供买家使用的类目筛选项，仍走目录的 JWT 和签名校验。
func (h *HGHandler) HGProductSpecFilters(w http.ResponseWriter, r *http.Request) {
	if _, ok := hgAuth(w, r); !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	sets, err := h.service.HGSpecFilters(ctx, r.URL.Query().Get("categoryId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, sets)
}
