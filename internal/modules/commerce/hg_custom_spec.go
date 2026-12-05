package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"encoding/json"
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

// HGCustomSpecValue 保存同商品私有值和可选标准映射，不替代原 SKU 选择身份。
type HGCustomSpecValue struct {
	AttributeID string `json:"attributeId"`                 // 自定义维度或允许自定义值的已绑定销售维度。
	ID          string `json:"id"`                          // cv_ 前缀稳定值 ID，最长32位安全 ASCII。
	Label       string `json:"label"`                       // 仅本商品使用的显示值，最长64字符。
	CanonicalID string `json:"canonicalOptionId,omitempty"` // 可选：本字段模板允许的标准值，搜索投影使用。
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
	count := make(map[string]int)
	for _, v := range custom.Values {
		a := definitions[v.AttributeID]
		key := HGSpecPair{AttributeID: v.AttributeID, ValueID: v.ID}
		labelKey := HGSpecPair{AttributeID: v.AttributeID, ValueID: strings.ToLower(v.Label)}
		if a.Kind != "sale" || !a.AllowCustom || !hgPrivateSpecID(v.ID, hgPrivateValuePrefix) ||
			!hgText(v.Label, min(64, a.hgTextLimit()), true) || byPair[key].ID != "" || labels[labelKey] ||
			slices.ContainsFunc(a.Options, func(opt HGAttributeOption) bool { return opt.ID == v.ID || strings.EqualFold(opt.Label, v.Label) }) ||
			(v.CanonicalID != "" && !slices.ContainsFunc(a.Options, func(opt HGAttributeOption) bool { return opt.ID == v.CanonicalID })) {
			return nil, nil, ErrHGAttributeInvalid
		}
		count[a.ID]++
		if count[a.ID] > hgMaxTemplateValues {
			return nil, nil, ErrHGAttributeInvalid
		}
		byPair[key], labels[labelKey] = v, true
	}
	return ordered, byPair, nil
}

func hgReadVersionCustomSpecs(ctx context.Context, db hgTemplateQuerier, product string, version uint64) (*HGCustomSpecConfig, error) {
	var raw []byte
	if err := db.QueryRowContext(ctx, q.HGCommerceVersionCustomSpecsSQL, product, version).Scan(&raw); err != nil {
		return nil, err
	}
	var cfg *HGCustomSpecConfig
	if raw != nil {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}
