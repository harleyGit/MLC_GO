package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"cmp"
	"context"
	"encoding/json"
	"slices"
)

// HGTemplateBinding 限定一个公共属性在本类目的角色。公共身份、名称、数据类型、有效选项从字典编译。
type HGTemplateBinding struct {
	Rule         HGAttributeDefinition `json:"rule"`                // 规则包含稳定 attributeId 和类目覆盖，不可伪造字典身份。
	OptionPolicy string                `json:"optionPolicy"`        // all、whitelist、none；空沿用 all。
	OptionIDs    []string              `json:"optionIds,omitempty"` // 白名单标准值 ID；与其它策略互斥。
	Defaults     *[]string             `json:"defaults,omitempty"`  // nil 沿用字典建议；空数组明确不预填。
}

// HGCategoryRules 是一个类目层的运维配置，不是商家直接依赖的跨层草稿。
type HGCategoryRules struct {
	Bindings              []HGTemplateBinding `json:"bindings"`                        // 本层新增及覆盖，最多40个。
	ExcludeIDs            []string            `json:"excludeIds,omitempty"`            // 从祖先显式排除普通属性，不能排除锁定合规项。
	AllowCustomDimension  bool                `json:"allowCustomDimension,omitempty"`  // 本层开放商品私有规格名称；会员卡不开放。
	MaxSaleDimensions     int                 `json:"maxSaleDimensions,omitempty"`     // 该类目表单最多销售维度；0 沿用平台上限。
	MaxSKUCount           int                 `json:"maxSkuCount,omitempty"`           // 单商品最多 SKU 数；0 沿用平台上限。
	MinSaleDimensions     int                 `json:"minSaleDimensions,omitempty"`     // 一个商品至少选择多少个销售维度；0 允许默认款。
	DisableSaleDimensions bool                `json:"disableSaleDimensions,omitempty"` // 禁用可选规格及商品专属维度。
	RequireCompleteMatrix bool                `json:"requireCompleteMatrix,omitempty"` // true 要求提交选定候选值的全部组合。
}

type hgTemplateLayer struct {
	category   string                  // 该规则层的来源类目，以实际父链为准。
	version    uint32                  // 只读取该类目已发布的最新运维版本。
	attributes []HGAttributeDefinition // 发布时冻结的定义；只有本层绑定的 ID 能参与继承。
	rules      *HGCategoryRules        // 本层规则；空表示历史内联模板。
}

type hgTemplateTerm struct {
	attr    HGAttributeDefinition // 内联已存在的祖先定义，或绑定仅包含类目覆盖。
	binding *HGTemplateBinding    // 非空须从当前字典编译选项及类型。
}

func hgReadTemplateLayers(ctx context.Context, db hgAttributeQuerier, category, kind string, includeLocal bool) ([]hgTemplateLayer, error) {
	rows, err := db.QueryContext(ctx, q.HGCommerceTemplateLayersSQL, category, kind, includeLocal, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	layers := make([]hgTemplateLayer, 0, hgMaxCategoryDepth)
	for rows.Next() {
		var layer hgTemplateLayer
		var attrs, rules []byte
		if err = rows.Scan(&layer.category, &layer.version, &attrs, &rules); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(attrs, &layer.attributes); err != nil {
			return nil, err
		}
		if rules != nil {
			if err = json.Unmarshal(rules, &layer.rules); err != nil {
				return nil, err
			}
		}
		layers = append(layers, layer)
	}
	return layers, rows.Err()
}

func hgMergeCategoryLayer(terms map[string]hgTemplateTerm, layer hgTemplateLayer) error {
	if layer.rules == nil {
		for _, a := range layer.attributes {
			if old := terms[a.ID]; old.attr.Forced {
				return ErrHGTemplateInvalid
			}
			terms[a.ID] = hgTemplateTerm{attr: a}
		}
	} else {
		if len(layer.rules.Bindings) > hgMaxTemplateAttrs || len(layer.rules.ExcludeIDs) > hgMaxTemplateAttrs {
			return hgTemplateIssue("", "attributeId", "本层最多配置 40 个属性绑定及 40 个继承排除项。")
		}
		used := make(map[string]bool, len(layer.rules.Bindings)+len(layer.rules.ExcludeIDs))
		for _, id := range layer.rules.ExcludeIDs {
			if entry, exists := terms[id]; !exists || entry.attr.Forced || used[id] {
				return hgTemplateIssue(id, "excludeIds", "该继承属性不存在、已重复排除或属于上级强制合规项。")
			}
			used[id] = true
			delete(terms, id)
		}
		for _, binding := range layer.rules.Bindings {
			id := binding.Rule.ID
			if !hgID(id) || len(id) > 32 || used[id] || terms[id].attr.Forced {
				return hgTemplateIssue(id, "attributeId", "属性 ID 无效、重复，或该属性为不可覆盖的上级强制合规项。")
			}
			used[id] = true
			terms[id] = hgTemplateTerm{attr: binding.Rule, binding: &binding}
		}
	}
	if len(terms) > hgMaxTemplateAttrs {
		return hgTemplateIssue("", "attributeId", "继承与本层合计不能超过 40 个属性。")
	}
	return nil
}

func hgReadBindingLibrary(ctx context.Context, db hgAttributeQuerier, ids []string, writing bool) (map[string]HGAttributeLibraryItem, error) {
	found := make(map[string]HGAttributeLibraryItem, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	slices.Sort(ids)
	raw, _ := json.Marshal(ids)
	query := q.HGCommerceTemplateLibrarySQL
	if writing {
		query = q.HGCommerceTemplateLibraryWriteSQL
	}
	rows, err := db.QueryContext(ctx, query, raw)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item HGAttributeLibraryItem
		var defaults, options, valuePolicy []byte
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.DataType, &item.UnitDimension, &item.DefaultUnit, &defaults,
			&item.SKUCapable, &item.FilterCapable, &valuePolicy, &options); err != nil {
			return nil, err
		}
		if len(valuePolicy) != 0 {
			if err = json.Unmarshal(valuePolicy, &item.ValuePolicy); err != nil {
				return nil, err
			}
		}
		if err = json.Unmarshal(defaults, &item.DefaultValues); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(options, &item.Options); err != nil {
			return nil, err
		}
		item.hgResolveCapabilities()
		found[item.ID] = item
	}
	return found, rows.Err()
}

func hgCompileBinding(b HGTemplateBinding, lib HGAttributeLibraryItem) (HGAttributeDefinition, error) {
	a := b.Rule
	lib.hgResolveCapabilities()
	if a.Kind == "sale" && !*lib.SKUCapable {
		return a, hgTemplateIssue(a.ID, "kind", "属性库未开放该属性的销售规格能力。")
	}
	if (a.Filterable || a.Searchable) && !*lib.FilterCapable {
		return a, hgTemplateIssue(a.ID, "filterable", "属性库未开放该属性的筛选或公开搜索能力。")
	}
	// 类目可覆盖显示名称；字典身份和商品 SKU 仍取稳定 ID。
	if a.Name == "" {
		a.Name = lib.Name
	}
	a.Code, a.DataType, a.UnitDimension = lib.Code, lib.DataType, lib.UnitDimension
	a.Options, a.DefaultValues = nil, nil
	if a.Unit == "" {
		a.Unit = lib.DefaultUnit
	}
	if a.InputType == "" {
		switch lib.DataType {
		case "enum", "reference":
			a.InputType = "select"
			if a.Kind == "sale" {
				a.InputType = "multi_select"
			}
		case "integer", "decimal":
			a.InputType = "number"
		case "string":
			a.InputType = "text"
		default:
			a.InputType = lib.DataType
		}
	}
	policy := b.OptionPolicy
	if policy == "" {
		policy = "all"
	}
	if len(b.OptionIDs) > hgMaxTemplateOptions || (policy != "whitelist" && len(b.OptionIDs) != 0) ||
		(policy != "all" && policy != "whitelist" && policy != "none") || (policy == "whitelist" && len(b.OptionIDs) == 0) ||
		(!hgEnumAttribute(lib.DataType) && policy == "whitelist") {
		return a, hgTemplateIssue(a.ID, "optionPolicy", "标准值范围无效；使用白名单时至少选择一项且至多 50 项。")
	}
	for _, option := range lib.Options {
		if policy == "all" || (policy == "whitelist" && slices.Contains(b.OptionIDs, option.ID)) {
			a.Options = append(a.Options, HGAttributeOption{ID: option.ID, Label: option.Label, Hex: option.Hex})
		}
	}
	if policy == "whitelist" && len(a.Options) != len(b.OptionIDs) {
		return a, hgTemplateIssue(a.ID, "hgOptionsText", "白名单存在重复、已停用或不属于当前属性的选项。")
	}
	if err := hgCompileValuePolicy(&a, lib.ValuePolicy); err != nil {
		return a, err
	}
	if hgEnumAttribute(lib.DataType) && len(a.Options) < max(a.MinValues, 1) && !a.AllowCustom && !a.hgCanCreateSpecValue() {
		return a, hgTemplateIssue(a.ID, "optionPolicy", "允许的标准值不足，无法满足该属性的最少选值要求。")
	}
	if b.Defaults != nil {
		a.DefaultValues = *b.Defaults
	} else {
		for _, value := range lib.DefaultValues {
			if _, valid := a.hgLabel(value); valid && len(a.DefaultValues) < a.hgValueLimit() {
				a.DefaultValues = append(a.DefaultValues, value)
			}
		}
	}
	return a, nil
}

// hgCompileCategoryRules 复用已发布的祖先定义；只用当前字典编译运维正在编辑的本层绑定。
func hgCompileCategoryRules(ctx context.Context, db hgAttributeQuerier, category, kind string, rules *HGCategoryRules, writing bool) ([]HGAttributeDefinition, error) {
	if (rules.AllowCustomDimension && kind != HGPhysical) || rules.MaxSaleDimensions < 0 || rules.MaxSaleDimensions > hgMaxSaleDimensions ||
		rules.MaxSKUCount < 0 || rules.MaxSKUCount > hgMaxSKUs || rules.MinSaleDimensions < 0 || rules.MinSaleDimensions > hgMaxSaleDimensions ||
		(rules.MaxSaleDimensions > 0 && rules.MinSaleDimensions > rules.MaxSaleDimensions) ||
		(rules.DisableSaleDimensions && (rules.MinSaleDimensions != 0 || rules.AllowCustomDimension)) {
		return nil, hgTemplateIssue("", "skuPolicy", "请核对销售维度开关、最少与最多维度及 SKU 上限。")
	}
	layers, err := hgReadTemplateLayers(ctx, db, category, kind, false)
	if err != nil {
		return nil, err
	}
	terms := make(map[string]hgTemplateTerm)
	for _, layer := range layers {
		if err = hgMergePublishedTemplateLayer(terms, layer); err != nil {
			return nil, err
		}
	}
	if err = hgMergeCategoryLayer(terms, hgTemplateLayer{rules: rules}); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(terms))
	termIDs := make([]string, 0, len(terms))
	for id, term := range terms {
		termIDs = append(termIDs, id)
		if term.binding != nil {
			ids = append(ids, id)
		}
	}
	library, err := hgReadBindingLibrary(ctx, db, ids, writing)
	if err != nil {
		return nil, err
	}
	result := make([]HGAttributeDefinition, 0, len(terms))
	slices.Sort(termIDs) // 同时存在多个问题时，首个定位保持稳定。
	for _, id := range termIDs {
		term := terms[id]
		a := term.attr
		if term.binding != nil {
			item, ok := library[id]
			if !ok {
				return nil, hgTemplateIssue(id, "attributeId", "该公共属性已停用或不存在。")
			}
			a, err = hgCompileBinding(*term.binding, item)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, a)
	}
	hgSortCompiledAttributes(result)
	if err := hgCheckTemplateAttributes(result); err != nil {
		return nil, err
	}
	if !hgTemplatePolicyFits(result, rules) {
		return nil, hgTemplateIssue("", "skuPolicy", "有效销售规格与本类目 SKU 维度规则不一致，请检查本层及继承配置。")
	}
	return result, nil
}

// hgTemplatePolicyFits 同时核对继承后的配置。允许自定义时，最小维度可由商家补齐。
func hgTemplatePolicyFits(attributes []HGAttributeDefinition, rules *HGCategoryRules) bool {
	if rules == nil {
		return true
	}
	count := 0
	for _, attr := range attributes {
		if attr.Kind == "sale" {
			count++
		}
	}
	return (!rules.DisableSaleDimensions || count == 0) &&
		(rules.MaxSaleDimensions == 0 || count <= rules.MaxSaleDimensions) &&
		(rules.AllowCustomDimension || count >= rules.MinSaleDimensions)
}

func hgTemplateDimensionLimit(attributes []HGAttributeDefinition, limit int) bool {
	if limit == 0 {
		return true
	}
	for _, attr := range attributes {
		if attr.Kind == "sale" {
			limit--
		}
	}
	return limit >= 0
}

func hgSortCompiledAttributes(result []HGAttributeDefinition) {
	slices.SortFunc(result, func(a, b HGAttributeDefinition) int {
		if order := cmp.Compare(a.SortOrder, b.SortOrder); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
