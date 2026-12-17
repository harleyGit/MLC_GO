package commerce

import (
	commerceevents "MLC_GO/internal/events/commerce"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgpermission "MLC_GO/internal/pkg/permission"
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	HGPhysical            = "PHYSICAL"        // 沿用人民币实物商品协议。
	HGMembershipCard      = "MEMBERSHIP_CARD" // 独立于旧 M 币展示型会员商品。
	hgDefaultTemplate     = 1                 // 无平台配置的普通实物叶子类目使用空模板。
	hgMaxTemplateAttrs    = 40                // 每个模板全部属性上限，包含基础属性、销售规格与履约属性。
	hgMaxSaleDimensions   = 5                 // 每个 SPU 最多五个销售维度。
	hgMaxTemplateOptions  = 50                // 单一属性标准候选项上限。
	hgMaxTemplateValues   = 20                // 任一属性每次最多选择多少项。
	hgCustomSpecPrefix    = "custom:"         // 自定义值携带纯文本，前缀不是标准候选 ID 的合法字符。
	hgCategoryPublishSize = 200               // 类目选择器单页上限。
)

var (
	ErrHGTemplateChanged    = errors.New("类目模板已更新，请重新加载")
	ErrHGTemplateInvalid    = errors.New("类目模板或商品类型无效")
	ErrHGAttributeRequired  = errors.New("缺少必填商品属性或销售规格")
	ErrHGAttributeInvalid   = errors.New("商品属性或销售规格不符合模板")
	ErrHGCategoryNotAllowed = errors.New("请选择当前店铺可经营的叶子类目")
)

// HGAttributeOption 是平台模板枚举值协议；已使用的 ID 不应重用为另一种规格。
type HGAttributeOption struct {
	ID    string `json:"id"`            // 稳定选项 ID，最长 32 位安全 ASCII。
	Label string `json:"label"`         // 展示文案，1-64 字符，不参与标准 SKU 身份计算。
	Hex   string `json:"hex,omitempty"` // 标准颜色色块；空表示只展示文案。
}

// HGAttributeDefinition 是类目模板动态表单协议，销售规格独立于基础、履约参数。
type HGAttributeDefinition struct {
	ID            string                  `json:"attributeId"`               // 稳定属性 ID，最长 32 位安全 ASCII。
	Name          string                  `json:"name"`                      // 展示名称，1-32 字符，同模板不能重复。
	Kind          string                  `json:"kind"`                      // basic、sale、detail、fulfillment、compliance、entitlement、customization。
	InputType     string                  `json:"inputType"`                 // 表单控件，须与库类型和类目角色兼容。
	Required      bool                    `json:"required,omitempty"`        // 提交商品时是否必须有值。
	Filterable    bool                    `json:"filterable,omitempty"`      // 是否可用于后续目录筛选。
	AllowCustom   bool                    `json:"allowCustom,omitempty"`     // 旧模板的自定义开关，与 valuePolicy 互斥。
	MaxValues     int                     `json:"maxValues,omitempty"`       // 多选上限 1-20；未指定为 1。
	MaxLength     int                     `json:"maxLength,omitempty"`       // 文本字符上限 1-512；未指定为 64。
	Min           *float64                `json:"min,omitempty"`             // 数值属性最小值；空表示无额外下界。
	Max           *float64                `json:"max,omitempty"`             // 数值属性最大值；空表示无额外上界。
	Unit          string                  `json:"unit,omitempty"`            // 参数展示单位；空表示无单位。
	Options       []HGAttributeOption     `json:"options,omitempty"`         // 标准枚举，最多 50 项；非枚举不配置。
	DefaultValues []string                `json:"defaultValues,omitempty"`   // 可编辑的默认值；枚举用选项 ID，空表示不预选。
	Code          string                  `json:"code,omitempty"`            // 编译后的公共属性业务编码；旧内联定义为空。
	DataType      string                  `json:"dataType,omitempty"`        // 公共属性数据语义；空为旧控件协议。
	UnitDimension string                  `json:"unitDimension,omitempty"`   // 计量量纲；空表示非计量。
	MinValues     int                     `json:"minValues,omitempty"`       // 有值时至少的选择数，0 无额外限制。
	SortOrder     int                     `json:"sortOrder,omitempty"`       // 同类目显示次序，数字小优先。
	DisplayGroup  string                  `json:"displayGroup,omitempty"`    // 买家参数分组名；空沿用历史无分组展示。
	SKUStyle      string                  `json:"skuDisplayStyle,omitempty"` // 销售规格显示 text/color_swatch/image；空沿用文字。
	Searchable    bool                    `json:"searchable,omitempty"`      // 允许进入公开搜索投影；与可筛选分别设置。
	Hidden        bool                    `json:"hiddenInDetail,omitempty"`  // 不对买家展示实际值，商家编辑和平台校验仍可见。
	ImageEnabled  bool                    `json:"imageEnabled,omitempty"`    // 该规格可用于商品展示图片；不影响现有 SKU 授权图。
	Forced        bool                    `json:"forced,omitempty"`          // 平台锁定的必填合规项，后代不可覆盖或排除。
	Conditions    *HGAttributeConditions  `json:"conditions,omitempty"`      // 基于本商品值的有限声明式显隐/必填规则。
	ValuePolicy   *HGAttributeValuePolicy `json:"valuePolicy,omitempty"`     // 编译后冻结的商品值策略；省略时保留旧模板解释。
}

// HGCategoryTemplate 是平台管理与商家读取共用的模板协议；已发布版本冻结，工作稿用 DraftRevision 锁定。
type HGCategoryTemplate struct {
	CategoryID            string                  `json:"categoryId"`                      // 叶子类目业务 ID。
	ProductType           string                  `json:"productType"`                     // PHYSICAL 或 MEMBERSHIP_CARD。
	Version               uint32                  `json:"templateVersion"`                 // 模板版本；实时合成时为叶子基准，保存商品后固定为快照版本。
	TemplateFingerprint   string                  `json:"templateFingerprint,omitempty"`   // 非空时提交须带回同一 SHA-256；历史合成快照也保留指纹。
	Published             bool                    `json:"published"`                       // 商家只可使用已发布版本。
	Attributes            []HGAttributeDefinition `json:"attributes"`                      // 展示顺序与校验规则；空数组为无额外属性的类目。
	Rules                 *HGCategoryRules        `json:"rules,omitempty"`                 // 只向运维返回的本层可编辑配置；发布端使用已编译属性。
	AllowCustomDimension  bool                    `json:"allowCustomDimension,omitempty"`  // 商家是否能添加仅本商品可用的规格名称。
	MaxSaleDimensions     int                     `json:"maxSaleDimensions,omitempty"`     // 类目最大销售维度，0 使用平台上限。
	MaxSKUCount           int                     `json:"maxSkuCount,omitempty"`           // 类目最大 SKU 数，0 使用平台上限。
	MinSaleDimensions     int                     `json:"minSaleDimensions,omitempty"`     // 商品至少选用的销售维度；0 允许默认 SKU。
	DisableSaleDimensions bool                    `json:"disableSaleDimensions,omitempty"` // 关闭规格时只允许一个默认 SKU。
	RequireCompleteMatrix bool                    `json:"requireCompleteMatrix,omitempty"` // 所选规格值的全部组合都必须提交；旧模板允许排除。
	DraftRevision         uint32                  `json:"draftRevision,omitempty"`         // 运维草稿锁；旧模板为 0，商家接口不返回。
}

// HGTemplateWrite 是平台保存或发布模板请求；发布只读此前保存的版本，不接收覆盖内容。
type HGTemplateWrite struct {
	CategoryID                   string                  `json:"categoryId"`                             // 启用的运营类目，可为继承源父节点。
	ProductType                  string                  `json:"productType"`                            // 模板所允许的商品类型。
	ExpectedVersion              uint32                  `json:"expectedVersion"`                        // 最新草稿版本；首次会员模板为 0，实物基础模板为 1。
	ExpectedRevision             *uint32                 `json:"expectedRevision,omitempty"`             // 编辑器额外匹配同一版本内的修订号；nil 为旧客户端。
	RestoreFromVersion           uint32                  `json:"restoreFromVersion,omitempty"`           // 根据同类目历史源模板创建独立草稿；可在初次保存前调整规则。
	ExpectedPublishedFingerprint string                  `json:"expectedPublishedFingerprint,omitempty"` // 编辑器发布前确认的线上基线 SHA-256；旧客户端省略。
	Attributes                   []HGAttributeDefinition `json:"attributes,omitempty"`                   // 保存时提交的完整属性定义；发布时省略。
	Rules                        *HGCategoryRules        `json:"rules,omitempty"`                        // 新模板的公共属性绑定与继承策略；与内联 attributes 互斥。
}

// HGPublishCategory 将正式发布选项与公开导航节点区分，仍从 /commerce/categories 返回。
type HGPublishCategory struct {
	HGCategory
	Path         string   `json:"path"`         // 业务名称组成的完整可读路径。
	ProductTypes []string `json:"productTypes"` // 当前已生效的商品类型；不包含虚拟 M 币导航。
	HasTemplate  bool     `json:"hasTemplate"`  // 是否存在平台发布的实物或会员卡模板，用于优先展示编辑默认值。
}

// HGPublishCategoryPage 是发布类目有界游标协议，按类目业务主键继续读取。
type HGPublishCategoryPage struct {
	List       []HGPublishCategory `json:"list"`       // 当前页最多 200 个末级类目；无结果为空数组。
	NextCursor string              `json:"nextCursor"` // 有下一页时为本页最后一个业务 ID，否则为空。
}

// HGAttributeValue 是草稿上的商品属性；选项用 ID，文本及数值为原始字符串。
type HGAttributeValue struct {
	AttributeID string   `json:"attributeId"` // 源模板属性 ID，销售维度通过 SKU 的 specPairs 提交。
	Values      []string `json:"values"`      // 有序值，数量受模板约束；未填写时不发送该属性。
}

// HGAttributeDisplay 是消费者详情的公开参数快照，不透出模板管理状态。
type HGAttributeDisplay struct {
	Group  string   `json:"group,omitempty"`  // 固定在商品快照上的参数分组；历史商品为空。
	Name   string   `json:"name"`             // 已审核版本中的参数名称。
	Values []string `json:"values"`           // 已转换标准选项文案的参数值。
	Unit   string   `json:"unit,omitempty"`   // 可选展示单位，空表示无单位。
	Hidden bool     `json:"hidden,omitempty"` // 仅店铺和审核员可见，买家接口在返回前剔除。
	Media  bool     `json:"media,omitempty"`  // 值为授权商品图时展示缩略图，不按文本解释。
}

func hgProductType(kind string) bool { return kind == HGPhysical || kind == HGMembershipCard }

func (a HGAttributeDefinition) hgValueLimit() int {
	limit := hgPolicyLimit(a.MaxValues, 1)
	if a.ValuePolicy != nil && a.ValuePolicy.hgCustom() {
		limit = min(limit, hgPolicyLimit(a.ValuePolicy.MaxPublishValues, hgMaxTemplateValues))
	}
	return limit
}

func (a HGAttributeDefinition) hgTextLimit() int {
	if a.MaxLength > 0 {
		return a.MaxLength
	}
	return 64
}

func hgLongText(value string, max int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max &&
		value == strings.TrimSpace(value) && !strings.ContainsAny(value, "<>\x00")
}

// hgLabel 校验一个动态属性值并返回展示文案；不信任商家提交的标准选项名称。
func (a HGAttributeDefinition) hgLabel(value string) (string, bool) {
	if a.DataType != "" && !hgEnumAttribute(a.DataType) && a.DataType != "boolean" {
		if !hgTypedAttributeValue(a.DataType, a.UnitDimension, value, a.hgTextLimit(), false) {
			return "", false
		}
		if a.ValuePolicy != nil && len(a.ValuePolicy.AllowedUnits) != 0 {
			_, unit, _ := strings.Cut(value, " ")
			if !slices.Contains(a.ValuePolicy.AllowedUnits, unit) {
				return "", false
			}
		}
		if number, numeric := hgConditionNumber(a, value); numeric {
			if a.Min != nil {
				bound, ok := hgAttributeBound(a, *a.Min)
				if !ok || number.Cmp(bound) < 0 {
					return "", false
				}
			}
			if a.Max != nil {
				bound, ok := hgAttributeBound(a, *a.Max)
				if !ok || number.Cmp(bound) > 0 {
					return "", false
				}
			}
		}
		return value, true
	}
	switch a.InputType {
	case "select", "multi_select", "color_select":
		for _, option := range a.Options {
			if value == option.ID {
				return option.Label, true
			}
		}
		label, custom := strings.CutPrefix(value, hgCustomSpecPrefix)
		if custom && a.AllowCustom && hgText(label, min(a.hgTextLimit(), 64), true) {
			for _, option := range a.Options {
				if strings.EqualFold(label, option.Label) {
					return "", false
				}
			}
			return label, true
		}
	case "text":
		return value, hgText(value, a.hgTextLimit(), true)
	case "textarea":
		return value, value != "" && hgLongText(value, a.hgTextLimit())
	case "number":
		// 单独校验十进制输入，拒绝指数、十六进制与特殊浮点文本；货币不走此校验。
		n, err := strconv.ParseFloat(value, 64)
		if err == nil && hgText(value, 24, true) && strings.Trim(value, "-0123456789.") == "" &&
			(a.Min == nil || n >= *a.Min) && (a.Max == nil || n <= *a.Max) {
			return value, true
		}
	case "boolean":
		if value == "true" {
			return "是", true
		}
		if value == "false" {
			return "否", true
		}
	}
	return "", false
}

func hgValidTemplateAttributes(attributes []HGAttributeDefinition) bool {
	return hgCheckTemplateAttributes(attributes) == nil
}

// hgCheckTemplateAttributes 保持历史读与写使用同一校验，同时为工作台提供首个具体字段。
func hgCheckTemplateAttributes(attributes []HGAttributeDefinition) error {
	if len(attributes) > hgMaxTemplateAttrs {
		return hgTemplateIssue("", "attributeId", "继承与本层合计不能超过 40 个属性。")
	}
	ids, names := make(map[string]bool, len(attributes)), make(map[string]bool, len(attributes))
	saleCount := 0
	for _, a := range attributes {
		name := strings.ToLower(a.Name)
		switch {
		case !hgID(a.ID) || len(a.ID) > 32 || ids[a.ID] || a.ID == "__proto__" || a.ID == "constructor" || a.ID == "prototype":
			return hgTemplateIssue(a.ID, "attributeId", "属性 ID 非法或重复。")
		case !hgText(a.Name, 32, true) || names[name]:
			return hgTemplateIssue(a.ID, "name", "显示名称无效或与模板内其他属性重复。")
		case !hgText(a.Unit, 16, false):
			return hgTemplateIssue(a.ID, "unit", "请填写合法、长度不超过 16 字符的单位。")
		case !hgText(a.DisplayGroup, 32, false):
			return hgTemplateIssue(a.ID, "displayGroup", "请填写合法、长度不超过 32 字符的参数分组。")
		case a.MaxLength < 0 || a.MaxLength > 512:
			return hgTemplateIssue(a.ID, "maxLength", "文本长度上限必须为 0 至 512；0 使用平台默认。")
		case a.MaxValues < 0 || a.MaxValues > hgMaxTemplateValues:
			return hgTemplateIssue(a.ID, "maxValues", "最多选值必须为 0 至 20；0 按一项处理。")
		case a.MinValues < 0 || a.MinValues > a.hgValueLimit():
			return hgTemplateIssue(a.ID, "minValues", "最少选值不能超过最多选值。")
		case len(a.Options) > hgMaxTemplateOptions:
			return hgTemplateIssue(a.ID, "hgOptionsText", "单个属性最多允许 50 个标准值。")
		case len(a.DefaultValues) > a.hgValueLimit():
			return hgTemplateIssue(a.ID, "hgDefaultsText", "默认值数量超过属性选择上限。")
		case a.SortOrder < -10000 || a.SortOrder > 10000:
			return hgTemplateIssue(a.ID, "sortOrder", "显示顺序必须在 -10000 至 10000 之间。")
		case a.Hidden && (a.Filterable || a.Searchable || a.Kind == "sale"):
			return hgTemplateIssue(a.ID, "hiddenInDetail", "不公开详情的属性不能作为销售规格或公开筛选。")
		case a.Forced && (a.Kind != "compliance" || !a.Required):
			return hgTemplateIssue(a.ID, "forced", "强制规则只允许用于必填合规项。")
		case a.ImageEnabled && a.Kind != "sale":
			return hgTemplateIssue(a.ID, "imageEnabled", "只有销售规格可绑定规格值图片。")
		case a.SKUStyle != "" && (a.Kind != "sale" || !slices.Contains([]string{"text", "color_swatch", "image"}, a.SKUStyle)),
			a.SKUStyle == "image" && !a.ImageEnabled:
			return hgTemplateIssue(a.ID, "skuDisplayStyle", "请核对规格展示样式和图片开关。")
		}
		ids[a.ID], names[name] = true, true
		enum := slices.Contains([]string{"select", "multi_select", "color_select"}, a.InputType)
		multi := a.InputType == "multi_select" || a.InputType == "color_select" || hgTypedSaleMeasurement(a)
		switch a.Kind {
		case "basic", "detail", "fulfillment", "compliance", "entitlement", "customization":
		case "sale":
			saleCount++
			if saleCount > hgMaxSaleDimensions {
				return hgTemplateIssue("", "skuPolicy", "继承与本层合计不能超过 5 个销售维度。")
			}
			if !multi {
				return hgTemplateIssue(a.ID, "inputType", "销售规格须使用支持多个候选值的控件。")
			}
		default:
			return hgTemplateIssue(a.ID, "kind", "属性角色无效。")
		}
		if !hgInputMatchesAttributeType(a, enum) {
			field := "inputType"
			if a.DataType == "measurement" && a.InputType == "measurement" {
				field = "unit"
			}
			return hgTemplateIssue(a.ID, field, "控件或单位与字典类型不兼容。")
		}
		if err := hgCheckDefinitionValuePolicy(a); err != nil {
			return err
		}
		switch {
		case !multi && a.MaxValues > 1:
			return hgTemplateIssue(a.ID, "maxValues", "单值控件最多只能选择一项。")
		case !enum && (len(a.Options) != 0 || a.AllowCustom), enum && len(a.Options) == 0 && !a.AllowCustom && !a.hgCanCreateSpecValue():
			return hgTemplateIssue(a.ID, "optionPolicy", "请核对该控件允许使用的标准值或自定义值。")
		case a.DataType == "reference" && a.AllowCustom:
			return hgTemplateIssue(a.ID, "allowCustom", "标准引用不接受自定义值。")
		case a.DataType == "media" && len(a.DefaultValues) != 0:
			return hgTemplateIssue(a.ID, "hgDefaultsText", "图片控件不能固定商品图片作为默认值。")
		case a.DataType == "media" && (a.Filterable || a.Searchable):
			return hgTemplateIssue(a.ID, "filterable", "商品图片不能作为公开筛选属性。")
		case a.InputType != "number" && a.InputType != "measurement" && (a.Min != nil || a.Max != nil),
			a.Min != nil && a.Max != nil && *a.Min > *a.Max:
			return hgTemplateIssue(a.ID, "min", "请核对数值边界与单位；最小值不能大于最大值。")
		}
		for i, b := range []*float64{a.Min, a.Max} {
			if a.DataType != "" && b != nil {
				if _, ok := hgAttributeBound(a, *b); !ok {
					return hgTemplateIssue(a.ID, []string{"min", "max"}[i], "边界值不符合字典的数值类型或量纲。")
				}
			}
		}
		optionIDs, labels := make(map[string]bool, len(a.Options)), make(map[string]bool, len(a.Options))
		for _, o := range a.Options {
			label := strings.ToLower(o.Label)
			if !hgID(o.ID) || len(o.ID) > 32 || optionIDs[o.ID] || !hgText(o.Label, 64, true) || labels[label] ||
				(o.Hex != "" && !hgAttributeHex.MatchString(o.Hex)) {
				return hgTemplateIssue(a.ID, "hgOptionsText", "标准值 ID、名称或色号无效，ID 与名称必须唯一。")
			}
			optionIDs[o.ID], labels[label] = true, true
		}
		defaults := make(map[string]bool, len(a.DefaultValues))
		for _, value := range a.DefaultValues {
			label, valid := a.hgLabel(value)
			key := strings.ToLower(label)
			if hgTypedSaleMeasurement(a) {
				key, _ = hgSpecInputIdentity(a, value)
			}
			if !valid || defaults[key] {
				return hgTemplateIssue(a.ID, "hgDefaultsText", "默认值不匹配类型、数值边界或标准值范围，且不能重复。")
			}
			defaults[key] = true
		}
	}
	return hgCheckAttributeConditions(attributes)
}

func hgInputMatchesAttributeType(a HGAttributeDefinition, enum bool) bool {
	if a.DataType != "measurement" && a.UnitDimension != "" {
		return false
	}
	switch a.DataType {
	case "":
		return enum || slices.Contains([]string{"text", "textarea", "number", "boolean"}, a.InputType)
	case "enum", "reference":
		return enum && a.Unit == ""
	case "string":
		return a.InputType == "text" || a.InputType == "textarea"
	case "integer", "decimal":
		return a.InputType == "number"
	case "measurement":
		return a.InputType == "measurement" && hgCompatibleAttributeUnit(a.UnitDimension, a.Unit)
	case "boolean", "date", "media", "object":
		return a.InputType == a.DataType
	default:
		return false
	}
}

type hgTemplateQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func hgReadTemplate(ctx context.Context, db hgTemplateQuerier, category, kind string, version uint32, admin bool) (HGCategoryTemplate, error) {
	result := HGCategoryTemplate{CategoryID: category, ProductType: kind, Attributes: []HGAttributeDefinition{}}
	query, args := q.HGCommerceTemplateCurrentSQL, []any{category, kind}
	if admin && version != 0 {
		query, args = q.HGCommerceTemplateAdminVersionSQL, append(args, version)
	} else if admin {
		query = q.HGCommerceTemplateLatestSQL
	} else if version != 0 {
		query, args = q.HGCommerceTemplateVersionSQL, append(args, version)
	}
	var raw, rules, hash []byte
	fields := []any{&result.Version, &result.Published, &raw, &rules, &hash}
	if admin {
		fields = append(fields, &result.DraftRevision)
	}
	err := db.QueryRowContext(ctx, query, args...).Scan(fields...)
	if err == nil {
		err = hgDecodeTemplate(&result, raw, rules, hash, admin)
		return result, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return HGCategoryTemplate{}, err
	}
	if kind == HGPhysical && (version == 0 || version == hgDefaultTemplate) {
		if !admin && version == 0 {
			var membershipOnly bool
			if err = db.QueryRowContext(ctx, q.HGCommerceTemplateOtherTypeSQL, category).Scan(&membershipOnly); err != nil {
				return HGCategoryTemplate{}, err
			}
			if membershipOnly {
				return HGCategoryTemplate{}, ErrHGTemplateInvalid
			}
		}
		result.Version, result.Published = hgDefaultTemplate, true
		return result, nil
	}
	if admin {
		if version != 0 {
			return result, sql.ErrNoRows
		}
		return result, nil
	}
	if version != 0 {
		return HGCategoryTemplate{}, ErrHGTemplateChanged
	}
	return HGCategoryTemplate{}, ErrHGTemplateInvalid
}

func hgDecodeTemplate(result *HGCategoryTemplate, raw, rules, hash []byte, admin bool) error {
	if err := json.Unmarshal(raw, &result.Attributes); err != nil {
		return err
	}
	result.TemplateFingerprint = hex.EncodeToString(hash)
	if rules != nil {
		var config HGCategoryRules
		if err := json.Unmarshal(rules, &config); err != nil {
			return err
		}
		result.hgApplyTemplateConfig(&config)
		hgSortCompiledAttributes(result.Attributes)
		if admin {
			result.Rules = &config
		}
	}
	return nil
}

// hgApplyTemplateConfig 将本类目的编辑策略复制到版本协议，清空规则时还原平台默认。
func (t *HGCategoryTemplate) hgApplyTemplateConfig(rules *HGCategoryRules) {
	if rules == nil {
		rules = &HGCategoryRules{}
	}
	t.AllowCustomDimension = rules.AllowCustomDimension
	t.MaxSaleDimensions = rules.MaxSaleDimensions
	t.MaxSKUCount = rules.MaxSKUCount
	t.MinSaleDimensions = rules.MinSaleDimensions
	t.DisableSaleDimensions = rules.DisableSaleDimensions
	t.RequireCompleteMatrix = rules.RequireCompleteMatrix
}

// HGPublishCategories 返回已批准店铺可经营的普通叶子类目，使用真实公开类目 API 的发布视图。
func (s *HGService) HGPublishCategories(ctx context.Context, user, after string) (HGPublishCategoryPage, error) {
	if user == "" || (after != "" && !hgID(after)) {
		return HGPublishCategoryPage{}, ErrHGInvalid
	}
	var shop string
	if err := s.repo.db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&shop); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HGPublishCategoryPage{}, ErrHGMerchantRequired
		}
		return HGPublishCategoryPage{}, err
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommercePublishCategoryPageSQL, shop, after, hgMallCoinCategoryID, hgCategoryPublishSize+1)
	if err != nil {
		return HGPublishCategoryPage{}, err
	}
	defer rows.Close()
	result := HGPublishCategoryPage{List: make([]HGPublishCategory, 0, hgCategoryPublishSize)}
	for rows.Next() {
		if len(result.List) == hgCategoryPublishSize {
			result.NextCursor = result.List[hgCategoryPublishSize-1].ID
			break
		}
		var item HGPublishCategory
		var physical, membership, inheritedPhysical bool
		if err = rows.Scan(&item.ID, &item.Name, &item.ParentID, &item.Depth, &item.ImageURL, &item.Path, &physical, &membership, &inheritedPhysical); err != nil {
			return HGPublishCategoryPage{}, err
		}
		item.HasTemplate = physical || membership || inheritedPhysical
		if physical || !membership {
			item.ProductTypes = append(item.ProductTypes, HGPhysical)
		}
		if membership {
			item.ProductTypes = append(item.ProductTypes, HGMembershipCard)
		}
		result.List = append(result.List, item)
	}
	return result, rows.Err()
}

// HGTemplate 只允许商家读取可经营普通叶子类目的已发布版本；平台读最新版本可见待发布配置。
func (s *HGService) HGTemplate(ctx context.Context, user, category, kind string, version uint32, admin bool) (HGCategoryTemplate, error) {
	if user == "" || !hgID(category) || category == hgMallCoinCategoryID || !hgProductType(kind) {
		return HGCategoryTemplate{}, ErrHGTemplateInvalid
	}
	query := q.HGCommerceTemplateCategorySQL
	args := []any{category}
	if admin {
		if err := s.hgAttributeAccess(ctx, user, hgpermission.HGMallTemplateRead); err != nil {
			return HGCategoryTemplate{}, err
		}
	} else {
		var shop string
		if err := s.repo.db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&shop); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return HGCategoryTemplate{}, ErrHGMerchantRequired
			}
			return HGCategoryTemplate{}, err
		}
		query, args = q.HGCommerceShopCategoryAllowedSQL, []any{shop, category}
	}
	var leaf string
	if err := s.repo.db.QueryRowContext(ctx, query, args...).Scan(&leaf); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HGCategoryTemplate{}, ErrHGCategoryNotAllowed
		}
		return HGCategoryTemplate{}, err
	}
	if !admin {
		if version == 0 {
			return hgReadEffectiveTemplate(ctx, s.repo.db, category, kind)
		}
		return s.hgReadCachedTemplate(ctx, category, kind, version)
	}
	return hgReadTemplate(ctx, s.repo.db, category, kind, version, true)
}

// HGWriteTemplate 对启用类目串行分配版本，父节点模板可用于继承；只允许发布刚保存的最新版本。
func (s *HGService) HGWriteTemplate(ctx context.Context, user string, request HGTemplateWrite, publish bool) (HGCategoryTemplate, error) {
	hgAction := hgpermission.HGMallTemplateUpdate
	if publish {
		hgAction = hgpermission.HGMallTemplatePublish
	}
	if err := s.hgAttributeAccess(ctx, user, hgAction); err != nil {
		return HGCategoryTemplate{}, err
	}
	if request.RestoreFromVersion != 0 {
		if err := s.hgAttributeAccess(ctx, user, hgpermission.HGMallTemplateRestore); err != nil {
			return HGCategoryTemplate{}, err
		}
	}
	if !hgID(request.CategoryID) || request.CategoryID == hgMallCoinCategoryID || !hgProductType(request.ProductType) ||
		(publish && (len(request.Attributes) != 0 || request.Rules != nil || request.RestoreFromVersion != 0)) ||
		(publish && request.ExpectedRevision != nil && !hgValidTemplateFingerprint(request.ExpectedPublishedFingerprint)) ||
		(!publish && request.ExpectedPublishedFingerprint != "") ||
		(request.RestoreFromVersion != 0 && request.ExpectedRevision == nil) ||
		(request.Rules != nil && len(request.Attributes) != 0) {
		return HGCategoryTemplate{}, ErrHGTemplateInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	defer tx.Rollback()
	var category string
	if err = tx.QueryRowContext(ctx, q.HGCommerceTemplateCategoryLockSQL, request.CategoryID).Scan(&category); err != nil {
		return HGCategoryTemplate{}, err
	}
	latest, err := hgReadTemplate(ctx, tx, request.CategoryID, request.ProductType, 0, true)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	if !hgTemplateRevisionMatches(latest, request) {
		return HGCategoryTemplate{}, ErrHGTemplateChanged
	}
	if publish {
		if latest.Published && request.ExpectedRevision != nil && latest.DraftRevision != 0 {
			return latest, nil // 同一版本及修订号的发布重放不再写审计或更新指针。
		}
		if latest.Published || latest.Version == 0 {
			return HGCategoryTemplate{}, ErrHGTemplateChanged
		}
		if request.ExpectedRevision != nil {
			online, err := hgReadEditorPublished(ctx, tx, latest.CategoryID, latest.ProductType)
			if err != nil {
				return HGCategoryTemplate{}, err
			}
			fingerprint, err := hgPublishedTemplateFingerprint(online)
			if err != nil {
				return HGCategoryTemplate{}, err
			}
			if request.ExpectedPublishedFingerprint != fingerprint {
				return HGCategoryTemplate{}, ErrHGTemplateChanged
			}
		}
		check := HGTemplateWrite{CategoryID: latest.CategoryID, ProductType: latest.ProductType, Attributes: latest.Attributes, Rules: latest.Rules}
		compiled, compileErr := hgCompileTemplateWrite(ctx, tx, check, latest, true)
		if compileErr != nil {
			return HGCategoryTemplate{}, compileErr
		}
		before, err := json.Marshal(latest.Attributes)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		now, err := json.Marshal(compiled)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		if !bytes.Equal(before, now) { // 空切片和缺省字段使用相同 JSON 表示。
			return HGCategoryTemplate{}, ErrHGTemplateChanged // 依赖已变化，必须让管理员先核对并重新保存。
		}
		previous, err := hgReadTemplate(ctx, tx, latest.CategoryID, latest.ProductType, 0, false)
		if err != nil && !errors.Is(err, ErrHGTemplateInvalid) {
			return HGCategoryTemplate{}, err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceTemplatePublishAdminSQL, user, latest.CategoryID, latest.ProductType, latest.Version)); err != nil {
			return HGCategoryTemplate{}, err
		}
		latest.Published = true
		if err = hgWriteTemplateUsage(ctx, tx, latest); err != nil {
			return HGCategoryTemplate{}, err
		}
		if err = s.repo.hgCommerceAdminAudit(ctx, tx, user, commerceevents.HGTemplatePublishedEvent, latest.CategoryID,
			map[string]any{"productType": latest.ProductType, "version": latest.Version, "previousVersion": previous.Version,
				"changedAttributeIds": hgTemplateChangedIDs(previous.Attributes, latest.Attributes), "customDimension": latest.AllowCustomDimension}); err != nil {
			return HGCategoryTemplate{}, err
		}
	} else if request.ExpectedRevision != nil {
		latest, err = hgSaveTemplateDraft(ctx, tx, user, request, latest)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
	} else {
		compiled, compileErr := hgCompileTemplateWrite(ctx, tx, request, latest, true)
		if compileErr != nil {
			return HGCategoryTemplate{}, compileErr
		}
		latest.Version, err = hgNextCategoryTemplateVersion(ctx, tx, latest.CategoryID, latest.ProductType, latest.Version)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		latest.Published = false
		latest.DraftRevision = 0 // 旧协议创建独立版本，新记录沿用列的缺省修订。
		latest.Rules, latest.Attributes = request.Rules, compiled
		latest.hgApplyTemplateConfig(request.Rules)
		raw, marshalErr := json.Marshal(latest.Attributes)
		if marshalErr != nil {
			return HGCategoryTemplate{}, ErrHGTemplateInvalid
		}
		if request.Rules == nil {
			_, err = tx.ExecContext(ctx, q.HGCommerceTemplateSaveSQL, latest.CategoryID, latest.ProductType, latest.Version, raw, user)
		} else {
			rules, _ := json.Marshal(request.Rules)
			_, err = tx.ExecContext(ctx, q.HGCommerceTemplateCompiledSaveSQL, latest.CategoryID, latest.ProductType, latest.Version, raw, user, rules)
		}
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		if err = hgWriteTemplateUsage(ctx, tx, latest); err != nil {
			return HGCategoryTemplate{}, err
		}
	}
	return latest, tx.Commit()
}

func hgTemplateChangedIDs(before, after []HGAttributeDefinition) []string {
	old := make(map[string]HGAttributeDefinition, len(before))
	for _, attribute := range before {
		old[attribute.ID] = attribute
	}
	changed := make([]string, 0, len(before)+len(after))
	for _, attribute := range after {
		if !reflect.DeepEqual(old[attribute.ID], attribute) {
			changed = append(changed, attribute.ID)
		}
		delete(old, attribute.ID)
	}
	for id := range old {
		changed = append(changed, id)
	}
	slices.Sort(changed)
	return changed
}

func hgCompileTemplateWrite(ctx context.Context, db hgAttributeQuerier, input HGTemplateWrite, latest HGCategoryTemplate, writing bool) ([]HGAttributeDefinition, error) {
	if input.Rules != nil {
		return hgCompileCategoryRules(ctx, db, input.CategoryID, input.ProductType, input.Rules, writing)
	}
	// 旧运维客户端可继续提交原内联模板；已采用公共绑定的类目和受继承约束的分支不可降级绕过规则。
	if latest.Rules != nil {
		return nil, hgTemplateIssue("", "attributeId", "已使用公共属性库的类目不能改回内联模板。")
	}
	if err := hgCheckTemplateAttributes(input.Attributes); err != nil {
		return nil, err
	}
	layers, err := hgReadTemplateLayers(ctx, db, input.CategoryID, input.ProductType, false)
	if err != nil {
		return nil, err
	}
	if len(layers) != 0 {
		return nil, hgTemplateIssue("", "excludeIds", "当前类目有上级模板，请先转换为公共属性绑定。")
	}
	for _, a := range input.Attributes {
		if a.DataType != "" || a.Code != "" || a.Forced || a.ValuePolicy != nil {
			return nil, hgTemplateIssue(a.ID, "attributeId", "内联模板不能声明公共属性身份或强制合规规则。")
		}
	}
	if err := hgValidateInlineCapabilities(ctx, db, input.Attributes, writing); err != nil {
		return nil, err
	}
	return append([]HGAttributeDefinition{}, input.Attributes...), nil
}
