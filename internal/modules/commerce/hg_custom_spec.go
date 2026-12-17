package commerce

import (
	"slices"
	"strings"
)

const (
	hgPrivateDimensionPrefix = "dim_" // 自定义维度 ID 仅与当前 SPU 一同存储。
	hgPrivateValuePrefix     = "cv_"  // 自定义值 ID 独立于显示名称，不重写历史 custom: 哈希。
)

// HGCustomSpecConfig 是商品版本专属的规格配置，不会进入公共属性库。
type HGCustomSpecConfig struct {
	Dimensions []HGCustomSpecDimension `json:"dimensions,omitempty"` // 最多5个且计入实际销售维度总上限。
	Values     []HGCustomSpecValue     `json:"values,omitempty"`     // 至多 5×20 个商品级私有值。
}

// HGCustomSpecDimension 使用应用生成的稳定 ID；更名不改变 SKU 哈希。
type HGCustomSpecDimension struct {
	ID   string `json:"attributeId"` // dim_ 前缀，最长32位安全 ASCII。
	Name string `json:"name"`        // 商品内唯一显示名，1–32 字符。
}

// HGCustomSpecValue 是固定在商品内容版本中的规格值实例；映射和标签不参与 SKU 身份。
type HGCustomSpecValue struct {
	AttributeID string `json:"attributeId"`                 // 所属类目属性或本商品专属维度；同商品内与 ID 组成身份。
	ID          string `json:"id"`                          // 独立值是稳定 cv_ ID；仅标准别名直接沿用标准选项 ID。
	Label       string `json:"label"`                       // 仅本商品使用的显示值，最长64字符。
	CanonicalID string `json:"canonicalOptionId,omitempty"` // 可选：本字段模板允许的标准值，搜索投影使用。
}

// HGSpecValueReview 是审核人员可见的快照，不向买家返回未审核的名称或归类。
type HGSpecValueReview struct {
	AttributeID   string `json:"attributeId"`             // 待审模板或商品自有属性 ID。
	AttributeName string `json:"attributeName"`           // 同版本的属性名称。
	ValueID       string `json:"valueId"`                 // 同属性下的稳定规格实例 ID。
	Label         string `json:"label"`                   // 商家申请使用的实际展示名。
	StandardLabel string `json:"standardLabel,omitempty"` // 映射的快照标准名；未映射为空。
}

func hgSpecValuesForReview(template HGCategoryTemplate, custom *HGCustomSpecConfig) ([]HGSpecValueReview, error) {
	attributes, _, err := hgProductCustomSpecs(template, custom)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]HGAttributeDefinition, len(attributes))
	for _, a := range attributes {
		byID[a.ID] = a
	}
	result := make([]HGSpecValueReview, 0, len(custom.Values))
	for _, v := range custom.Values {
		a := byID[v.AttributeID]
		standard, _ := a.hgLabel(v.CanonicalID)
		result = append(result, HGSpecValueReview{
			AttributeID: a.ID, AttributeName: a.Name, ValueID: v.ID, Label: v.Label, StandardLabel: standard,
		})
	}
	return result, nil
}

func hgPrivateSpecID(id, prefix string) bool {
	return len(id) > len(prefix) && len(id) <= 32 && strings.HasPrefix(id, prefix) && hgID(id)
}

func hgProductCustomSpecs(template HGCategoryTemplate, custom *HGCustomSpecConfig) ([]HGAttributeDefinition, map[HGSpecPair]HGCustomSpecValue, error) {
	if custom == nil {
		return template.Attributes, nil, nil
	}
	if len(custom.Dimensions) > hgMaxSaleDimensions || len(custom.Values) > hgMaxSaleDimensions*hgMaxTemplateValues ||
		(len(custom.Dimensions) > 0 && !template.AllowCustomDimension) ||
		(len(custom.Dimensions) == 0 && len(custom.Values) == 0) {
		return nil, nil, ErrHGAttributeInvalid
	}
	ordered := slices.Clone(template.Attributes)
	definitions := make(map[string]HGAttributeDefinition, len(ordered)+len(custom.Dimensions))
	names := make(map[string]bool, len(ordered)+len(custom.Dimensions))
	for _, a := range ordered {
		definitions[a.ID], names[strings.ToLower(a.Name)] = a, true
	}
	for _, d := range custom.Dimensions {
		name := strings.ToLower(d.Name)
		if !hgPrivateSpecID(d.ID, hgPrivateDimensionPrefix) || !hgText(d.Name, 32, true) || names[name] || definitions[d.ID].ID != "" {
			return nil, nil, ErrHGAttributeInvalid
		}
		a := HGAttributeDefinition{ID: d.ID, Name: d.Name, Kind: "sale", InputType: "multi_select",
			AllowCustom: true, MaxValues: hgMaxTemplateValues, Required: true}
		ordered = append(ordered, a)
		definitions[d.ID], names[name] = a, true
	}
	byPair := make(map[HGSpecPair]HGCustomSpecValue, len(custom.Values))
	labels := make(map[HGSpecPair]bool, len(custom.Values))
	mappings := make(map[HGSpecPair]bool, len(custom.Values)) // 仅按同一属性的标准映射去重，不用于 SKU 计算。
	count := make(map[string]int)
	for _, v := range custom.Values {
		a := definitions[v.AttributeID]
		key := HGSpecPair{AttributeID: v.AttributeID, ValueID: v.ID}
		labelKey := HGSpecPair{AttributeID: v.AttributeID, ValueID: strings.ToLower(v.Label)}
		section := "attributes" // 商品发布工作台的错误锚点。
		if a.Kind == "sale" {
			section = "skus"
		}
		issue := func(message string) error {
			return hgPublishIssue(section, "attributes."+v.AttributeID, message, ErrHGAttributeInvalid)
		}
		if !a.hgCanCreateSpecValue() || (a.Kind == "sale" && template.DisableSaleDimensions) {
			return nil, nil, issue("该属性不开放商品自定义值。")
		}
		p := a.ValuePolicy
		alias := p != nil && p.Mode == hgStandardAlias
		limit := min(64, a.hgTextLimit())
		if p != nil {
			limit = min(limit, hgPolicyLimit(p.CustomLabelMaxLength, 32))
		}
		if (!alias && !hgPrivateSpecID(v.ID, hgPrivateValuePrefix)) ||
			(alias && (v.ID == "" || v.ID != v.CanonicalID)) ||
			!hgText(v.Label, limit, true) || byPair[key].ID != "" || labels[labelKey] ||
			slices.ContainsFunc(a.Options, func(opt HGAttributeOption) bool {
				return (!alias || opt.ID != v.ID) && (opt.ID == v.ID || strings.EqualFold(opt.Label, v.Label))
			}) {
			return nil, nil, issue("自定义值标识或名称无效、过长或重复。")
		}
		if (p != nil && p.hgNeedsMapping() && v.CanonicalID == "") ||
			(v.CanonicalID != "" && !slices.ContainsFunc(a.Options, func(opt HGAttributeOption) bool { return opt.ID == v.CanonicalID })) ||
			(p != nil && v.CanonicalID == hgOtherOptionID && !p.AllowOther) {
			return nil, nil, issue("请选择本类目允许使用的标准值作为归类。")
		}
		if p != nil && v.CanonicalID != "" && !p.AllowMultiplePerStandard {
			mapping := HGSpecPair{AttributeID: a.ID, ValueID: v.CanonicalID}
			if mappings[mapping] {
				return nil, nil, issue("本类目不允许多个自定义值归入同一标准值。")
			}
			mappings[mapping] = true
		}
		count[a.ID]++
		if count[a.ID] > hgMaxTemplateValues || (p != nil && count[a.ID] > hgPolicyLimit(p.MaxPublishValues, hgMaxTemplateValues)) {
			return nil, nil, issue("该属性的自定义值数量超过上限。")
		}
		byPair[key], labels[labelKey] = v, true
	}
	return ordered, byPair, nil
}
