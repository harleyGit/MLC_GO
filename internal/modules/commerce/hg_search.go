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
	AttributeID string              `json:"attributeId"`     // 已发布模板的稳定属性 ID。
	Name        string              `json:"name"`            // 面向买家的显示名称。
	Kind        string              `json:"kind"`            // sale 匹配 SKU；其他型别匹配同一商品版本参数。
	Options     []HGAttributeOption `json:"options"`         // 平台标准值；商家自定义值只在单商品选择器展示。
	Style       string              `json:"style,omitempty"` // color_swatch 为色块筛选；缺省为标准文字选项。
}

// HGSpecFilterSet 按商品类型区分同一类目下的筛选维度。
type HGSpecFilterSet struct {
	ProductType string         `json:"productType"` // PHYSICAL 或 MEMBERSHIP_CARD。
	Fields      []HGSpecFilter `json:"fields"`      // 已发布且公开的枚举字段，查询最多同时提交八个。
}

const (
	hgMaxFilterGroups = 8    // 同一页请求最多八个条件，销售规格仍不超过模板五维。
	hgMaxFilterValues = 8    // 同维度最多八个备选 ID，OR 语义。
	hgMaxFilterBytes  = 1536 // 自然限制 URL 和 SQL JSON 参数大小。
)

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
		template, err := hgReadEffectiveTemplate(ctx, s.repo.db, category, kind)
		if errors.Is(err, ErrHGTemplateInvalid) {
			continue // 当前类型未启用或合成规则冲突；不允许使用失效的筛选项。
		}
		if err != nil {
			return nil, err
		}
		set := HGSpecFilterSet{ProductType: kind}
		for _, attr := range template.Attributes {
			if attr.Filterable && !attr.Hidden && len(attr.Options) > 0 {
				field := HGSpecFilter{AttributeID: attr.ID, Name: attr.Name, Kind: attr.Kind, Options: attr.Options}
				if attr.SKUStyle == "color_swatch" || attr.InputType == "color_select" {
					field.Style = "color_swatch"
				}
				set.Fields = append(set.Fields, field)
			}
		}
		if len(set.Fields) > 0 {
			sets = append(sets, set)
		}
	}
	return sets, nil
}

func hgParseSearchGroups(raw string) ([][]HGSpecPair, error) {
	if len(raw) < 3 || len(raw) > hgMaxFilterBytes {
		return nil, ErrHGAttributeInvalid
	}
	groups := make([][]HGSpecPair, 0, hgMaxFilterGroups)
	seen := make(map[string]bool, hgMaxFilterGroups)
	for token := range strings.SplitSeq(raw, ",") {
		id, values, ok := strings.Cut(token, "=")
		if !ok || len(groups) == hgMaxFilterGroups || len(id) > 32 || !hgID(id) || seen[id] {
			return nil, ErrHGAttributeInvalid
		}
		seen[id] = true
		pairs := make([]HGSpecPair, 0, hgMaxFilterValues)
		for value := range strings.SplitSeq(values, "|") {
			pair := HGSpecPair{AttributeID: id, ValueID: value}
			if len(pairs) == hgMaxFilterValues || len(value) > 32 || !hgID(value) || slices.Contains(pairs, pair) {
				return nil, ErrHGAttributeInvalid
			}
			pairs = append(pairs, pair)
		}
		groups = append(groups, pairs)
	}
	return groups, nil
}

// HGSearchProducts 仅接受平台已公开的筛选维度，匹配 SKU 必须来自同一已发布内容版本。
func (s *HGService) HGSearchProducts(ctx context.Context, category, kind, cursor, raw string) (HGPage, error) {
	if !hgProductType(kind) {
		return HGPage{}, ErrHGTemplateInvalid
	}
	groups, err := hgParseSearchGroups(raw)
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
	base, sale := make([][]HGSpecPair, 0, len(groups)), make([][]HGSpecPair, 0, len(groups))
	fields := sets[byType].Fields
	for _, values := range groups {
		field := slices.IndexFunc(fields, func(f HGSpecFilter) bool { return f.AttributeID == values[0].AttributeID })
		if field < 0 {
			return HGPage{}, ErrHGAttributeInvalid
		}
		for _, pair := range values {
			if !slices.ContainsFunc(fields[field].Options, func(option HGAttributeOption) bool { return option.ID == pair.ValueID }) {
				return HGPage{}, ErrHGAttributeInvalid
			}
		}
		if fields[field].Kind == "sale" {
			sale = append(sale, values)
		} else {
			base = append(base, values)
		}
	}
	baseJSON, _ := json.Marshal(base)
	saleJSON, _ := json.Marshal(sale)
	return s.repo.hgSearchPage(ctx, kind, category, after, baseJSON, saleJSON)
}

func (r *HGRepository) hgSearchPage(ctx context.Context, kind, category string, after uint64, base, sale []byte) (HGPage, error) {
	rows, err := r.db.QueryContext(ctx, q.HGCommerceSearchPageSQL, kind, category, after, string(base), string(sale))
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
