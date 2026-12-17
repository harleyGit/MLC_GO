package commerce

import "slices"

const (
	hgStandardOnly  = "standard_only"
	hgStandardAlias = "standard_alias"
	hgCustomMapped  = "custom_mapped"
	hgCustomOpen    = "custom_open"
	hgTypedValue    = "typed_value"
	hgProductReview = "product_review"
	hgOtherOptionID = "other" // 必须是模板标准选项中的稳定 ID，不按“其他”显示文案猜测。
)

// HGAttributeValuePolicy 是公共字典能力上限及类目模板生效规则；nil 保留历史 allowCustom 协议。
type HGAttributeValuePolicy struct {
	Mode                     string   `json:"mode"`                               // standard_only、standard_alias、custom_mapped、custom_open、typed_value。
	MappingRequired          bool     `json:"mappingRequired,omitempty"`          // custom_mapped 可要求归类；别名模式始终要求映射。
	AllowOther               bool     `json:"allowOther,omitempty"`               // 允许自定义值映射到有效标准选项 other。
	AllowMultiplePerStandard bool     `json:"allowMultiplePerStandard,omitempty"` // true 才允许多个独立自定义值归入同一标准值。
	CustomLabelMaxLength     int      `json:"customLabelMaxLength,omitempty"`     // 展示名称上限 1–64 Unicode 字符；0 使用 32。
	MaxPublishValues         int      `json:"maxPublishValues,omitempty"`         // 每个商品本属性最多选择 1–20 个值；0 使用 20。
	ReviewPolicy             string   `json:"reviewPolicy,omitempty"`             // 自定义值随商品审核；空或 product_review。
	AllowedUnits             []string `json:"allowedUnits,omitempty"`             // typed_value 的计量单位白名单；空使用量纲单位。
}

func (p HGAttributeValuePolicy) hgCustom() bool {
	return p.Mode == hgStandardAlias || p.Mode == hgCustomMapped || p.Mode == hgCustomOpen
}

func (p HGAttributeValuePolicy) hgNeedsMapping() bool {
	return p.Mode == hgStandardAlias || p.MappingRequired
}

// hgPolicyLimit 区分省略上限和显式配置，校验通过后才用于发布。
func hgPolicyLimit(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	return value
}

func hgValidValuePolicy(p *HGAttributeValuePolicy, dataType, dimension, unit string) bool {
	if p == nil {
		return true
	}
	switch p.Mode {
	case hgStandardOnly:
		if !hgEnumAttribute(dataType) || len(p.AllowedUnits) != 0 {
			return false
		}
	case hgTypedValue:
		if dataType == "" || hgEnumAttribute(dataType) || len(p.AllowedUnits) > 7 {
			return false
		}
		if len(p.AllowedUnits) != 0 && (dataType != "measurement" || !slices.Contains(p.AllowedUnits, unit)) {
			return false
		}
		for i, allowed := range p.AllowedUnits {
			if !hgCompatibleAttributeUnit(dimension, allowed) || slices.Contains(p.AllowedUnits[:i], allowed) {
				return false
			}
		}
	case hgStandardAlias, hgCustomMapped, hgCustomOpen:
		return dataType == "enum" && len(p.AllowedUnits) == 0 &&
			(p.Mode == hgCustomMapped || !p.MappingRequired) &&
			(p.Mode != hgStandardAlias || !p.AllowMultiplePerStandard) &&
			p.CustomLabelMaxLength >= 0 && p.CustomLabelMaxLength <= 64 &&
			p.MaxPublishValues >= 0 && p.MaxPublishValues <= hgMaxTemplateValues &&
			(p.ReviewPolicy == "" || p.ReviewPolicy == hgProductReview)
	default:
		return false
	}
	return !p.MappingRequired && !p.AllowOther && !p.AllowMultiplePerStandard &&
		p.CustomLabelMaxLength == 0 && p.MaxPublishValues == 0 && p.ReviewPolicy == ""
}

// hgCompileValuePolicy 只让类目收紧字典能力；未配置新策略的历史规则保持原有解释。
func hgCompileValuePolicy(a *HGAttributeDefinition, library *HGAttributeValuePolicy) error {
	policy := a.ValuePolicy
	if policy == nil && library != nil && library.Mode == hgTypedValue {
		policy = library
	}
	if policy == nil {
		if library != nil && a.AllowCustom {
			return hgTemplateIssue(a.ID, "valuePolicy", "该属性已设置字典值策略，请用类目值策略替代旧的自定义开关。")
		}
		return nil
	}
	if a.AllowCustom {
		return hgTemplateIssue(a.ID, "valuePolicy", "值策略与旧的自定义开关不能同时使用。")
	}
	compiled := *policy // 不修改工作台草稿或共享字典对象。
	if compiled.hgCustom() {
		if !hgValidValuePolicy(&compiled, a.DataType, a.UnitDimension, a.Unit) {
			return hgTemplateIssue(a.ID, "valuePolicy", "请核对自定义模式、名称长度、选值上限和审核策略。")
		}
		if library == nil || !library.hgCustom() ||
			(compiled.Mode != hgStandardAlias && compiled.Mode != library.Mode && library.Mode != hgCustomOpen) ||
			(library.hgNeedsMapping() && !compiled.hgNeedsMapping()) ||
			(compiled.AllowOther && !library.AllowOther) ||
			(compiled.AllowMultiplePerStandard && !library.AllowMultiplePerStandard) ||
			(hgPolicyLimit(compiled.CustomLabelMaxLength, 32) > hgPolicyLimit(library.CustomLabelMaxLength, 32)) ||
			(hgPolicyLimit(compiled.MaxPublishValues, hgMaxTemplateValues) > hgPolicyLimit(library.MaxPublishValues, hgMaxTemplateValues)) {
			return hgTemplateIssue(a.ID, "valuePolicy", "类目的自定义类型、映射要求或上限超出字典允许范围。")
		}
		compiled.ReviewPolicy = hgProductReview
		if a.MaxValues == 0 && a.InputType != "select" {
			a.MaxValues = hgPolicyLimit(compiled.MaxPublishValues, hgMaxTemplateValues)
		}
	}
	if compiled.Mode == hgTypedValue && library != nil && len(library.AllowedUnits) != 0 {
		if len(compiled.AllowedUnits) == 0 {
			compiled.AllowedUnits = library.AllowedUnits
		}
		for _, unit := range compiled.AllowedUnits {
			if !slices.Contains(library.AllowedUnits, unit) {
				return hgTemplateIssue(a.ID, "valuePolicy", "类目计量单位必须属于字典的允许范围。")
			}
		}
	}
	a.ValuePolicy = &compiled
	return hgCheckDefinitionValuePolicy(*a)
}

func hgCheckDefinitionValuePolicy(a HGAttributeDefinition) error {
	p := a.ValuePolicy
	if p == nil {
		return nil
	}
	if a.AllowCustom || !hgValidValuePolicy(p, a.DataType, a.UnitDimension, a.Unit) {
		return hgTemplateIssue(a.ID, "valuePolicy", "取值模式或配置不适用于该属性类型，请核对默认单位、映射或上限。")
	}
	if !p.hgCustom() {
		return nil
	}
	if !slices.Contains([]string{"sale", "basic", "detail", "customization"}, a.Kind) {
		return hgTemplateIssue(a.ID, "valuePolicy", "自定义值仅适用于销售规格、基础、详情和定制属性。")
	}
	hasOther := slices.ContainsFunc(a.Options, func(option HGAttributeOption) bool { return option.ID == hgOtherOptionID })
	hasMapping := len(a.Options) > 0 && (p.AllowOther || !hasOther || len(a.Options) > 1)
	if (p.hgNeedsMapping() && !hasMapping) || (p.AllowOther && !hasOther) {
		return hgTemplateIssue(a.ID, "valuePolicy", "映射需要可用标准值，允许归类为其他时必须包含标准选项 other。")
	}
	if p.Mode == hgStandardAlias && len(a.Options) < a.MinValues {
		return hgTemplateIssue(a.ID, "optionPolicy", "标准别名不增加可选值数量；标准值数量不能少于最少选项。")
	}
	return nil
}

// hgCanCreateSpecValue 同时区分历史自定义字段和新策略下的商品范围。
func (a HGAttributeDefinition) hgCanCreateSpecValue() bool {
	if a.ValuePolicy != nil {
		return a.ValuePolicy.hgCustom()
	}
	return a.Kind == "sale" && a.AllowCustom
}
