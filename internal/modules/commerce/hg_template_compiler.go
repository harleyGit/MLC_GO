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
	Bindings             []HGTemplateBinding `json:"bindings"`                       // 本层新增及覆盖，最多40个。
	ExcludeIDs           []string            `json:"excludeIds,omitempty"`           // 从祖先显式排除普通属性，不能排除锁定合规项。
	AllowCustomDimension bool                `json:"allowCustomDimension,omitempty"` // 本层开放商品私有规格名称；会员卡不开放。
}

type hgTemplateLayer struct {
	attributes []HGAttributeDefinition // 仅旧版本没有公共引用时作为祖先层的原始定义。
	rules      *HGCategoryRules        // 本层规则；空表示历史内联模板。
}

type hgTemplateTerm struct {
	attr    HGAttributeDefinition // 内联已存在的祖先定义，或绑定仅包含类目覆盖。
	binding *HGTemplateBinding    // 非空须从当前字典编译选项及类型。
}

func hgReadTemplateLayers(ctx context.Context, db hgAttributeQuerier, category, kind string) ([]hgTemplateLayer, error) {
	rows, err := db.QueryContext(ctx, q.HGCommerceTemplateLayersSQL, category, kind, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	layers := make([]hgTemplateLayer, 0, hgMaxCategoryDepth-1)
	for rows.Next() {
		var layer hgTemplateLayer
		var attrs, rules []byte
		if err = rows.Scan(&attrs, &rules); err != nil {
			return nil, err
		}
		if rules != nil {
			err = json.Unmarshal(rules, &layer.rules)
		} else {
			err = json.Unmarshal(attrs, &layer.attributes)
		}
		if err != nil {
			return nil, err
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
			return ErrHGTemplateInvalid
		}
		used := make(map[string]bool, len(layer.rules.Bindings)+len(layer.rules.ExcludeIDs))
		for _, id := range layer.rules.ExcludeIDs {
			if entry, exists := terms[id]; !exists || entry.attr.Forced || used[id] {
				return ErrHGTemplateInvalid
			}
			used[id] = true
			delete(terms, id)
		}
		for _, binding := range layer.rules.Bindings {
			id := binding.Rule.ID
			if !hgID(id) || len(id) > 32 || used[id] || terms[id].attr.Forced {
				return ErrHGTemplateInvalid
			}
			used[id] = true
			terms[id] = hgTemplateTerm{attr: binding.Rule, binding: &binding}
		}
	}
	if len(terms) > hgMaxTemplateAttrs {
		return ErrHGTemplateInvalid
	}
	return nil
}

func hgReadBindingLibrary(ctx context.Context, db hgAttributeQuerier, ids []string) (map[string]HGAttributeLibraryItem, error) {
	found := make(map[string]HGAttributeLibraryItem, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	raw, _ := json.Marshal(ids)
	rows, err := db.QueryContext(ctx, q.HGCommerceTemplateLibrarySQL, raw)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item HGAttributeLibraryItem
		var defaults, options []byte
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.DataType, &item.UnitDimension, &item.DefaultUnit, &defaults, &options); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(defaults, &item.DefaultValues); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(options, &item.Options); err != nil {
			return nil, err
		}
		found[item.ID] = item
	}
	return found, rows.Err()
}

func hgCompileBinding(b HGTemplateBinding, lib HGAttributeLibraryItem) (HGAttributeDefinition, error) {
	a := b.Rule
	a.Name, a.Code, a.DataType, a.UnitDimension = lib.Name, lib.Code, lib.DataType, lib.UnitDimension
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
		return a, ErrHGTemplateInvalid
	}
	for _, option := range lib.Options {
		if policy == "all" || (policy == "whitelist" && slices.Contains(b.OptionIDs, option.ID)) {
			a.Options = append(a.Options, HGAttributeOption{ID: option.ID, Label: option.Label, Hex: option.Hex})
		}
	}
	if policy == "whitelist" && len(a.Options) != len(b.OptionIDs) {
		return a, ErrHGTemplateInvalid // 重复、停用及不属于当前属性的选项全部拒绝。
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

// hgCompileCategoryRules 仅在运维编译时读取祖先与字典，两次有界读取；发布后商家不递归。
func hgCompileCategoryRules(ctx context.Context, db hgAttributeQuerier, category, kind string, rules *HGCategoryRules) ([]HGAttributeDefinition, error) {
	if rules.AllowCustomDimension && kind != HGPhysical {
		return nil, ErrHGTemplateInvalid
	}
	layers, err := hgReadTemplateLayers(ctx, db, category, kind)
	if err != nil {
		return nil, err
	}
	terms := make(map[string]hgTemplateTerm)
	for _, layer := range append(layers, hgTemplateLayer{rules: rules}) {
		if err = hgMergeCategoryLayer(terms, layer); err != nil {
			return nil, err
		}
	}
	ids := make([]string, 0, len(terms))
	for id, term := range terms {
		if term.binding != nil {
			ids = append(ids, id)
		}
	}
	library, err := hgReadBindingLibrary(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	result := make([]HGAttributeDefinition, 0, len(terms))
	for id, term := range terms {
		a := term.attr
		if term.binding != nil {
			item, ok := library[id]
			if !ok {
				return nil, ErrHGTemplateInvalid
			}
			a, err = hgCompileBinding(*term.binding, item)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, a)
	}
	hgSortCompiledAttributes(result)
	if !hgValidTemplateAttributes(result) {
		return nil, ErrHGTemplateInvalid
	}
	return result, nil
}

func hgSortCompiledAttributes(result []HGAttributeDefinition) {
	slices.SortFunc(result, func(a, b HGAttributeDefinition) int {
		if order := cmp.Compare(a.SortOrder, b.SortOrder); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
