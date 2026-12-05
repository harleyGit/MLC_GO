package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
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
	ID    string `json:"id"`    // 稳定选项 ID，最长 32 位安全 ASCII。
	Label string `json:"label"` // 展示文案，1-64 字符，不参与标准 SKU 身份计算。
}

// HGAttributeDefinition 是类目模板动态表单协议，销售规格独立于基础、履约参数。
type HGAttributeDefinition struct {
	ID            string              `json:"attributeId"`             // 稳定属性 ID，最长 32 位安全 ASCII。
	Name          string              `json:"name"`                    // 展示名称，1-32 字符，同模板不能重复。
	Kind          string              `json:"kind"`                    // basic 基础、sale 销售、fulfillment 履约。
	InputType     string              `json:"inputType"`               // text、textarea、number、select、multi_select、color_select 或 boolean。
	Required      bool                `json:"required,omitempty"`      // 提交商品时是否必须有值。
	Filterable    bool                `json:"filterable,omitempty"`    // 是否可用于后续目录筛选。
	AllowCustom   bool                `json:"allowCustom,omitempty"`   // 多选或颜色选择是否允许自定义纯文本。
	MaxValues     int                 `json:"maxValues,omitempty"`     // 多选上限 1-20；未指定为 1。
	MaxLength     int                 `json:"maxLength,omitempty"`     // 文本字符上限 1-512；未指定为 64。
	Min           *float64            `json:"min,omitempty"`           // 数值属性最小值；空表示无额外下界。
	Max           *float64            `json:"max,omitempty"`           // 数值属性最大值；空表示无额外上界。
	Unit          string              `json:"unit,omitempty"`          // 参数展示单位；空表示无单位。
	Options       []HGAttributeOption `json:"options,omitempty"`       // 标准枚举，最多 50 项；非枚举不配置。
	DefaultValues []string            `json:"defaultValues,omitempty"` // 可编辑的默认值；枚举用选项 ID，空表示不预选。
}

// HGCategoryTemplate 是平台管理与商家读取共用的不可变模板版本协议。
type HGCategoryTemplate struct {
	CategoryID  string                  `json:"categoryId"`      // 叶子类目业务 ID。
	ProductType string                  `json:"productType"`     // PHYSICAL 或 MEMBERSHIP_CARD。
	Version     uint32                  `json:"templateVersion"` // 已存在的模板版本；仅平台未建立会员模板时返回 0。
	Published   bool                    `json:"published"`       // 商家只可使用已发布版本。
	Attributes  []HGAttributeDefinition `json:"attributes"`      // 展示顺序与校验规则；空数组为无额外属性的类目。
}

// HGTemplateWrite 是平台保存或发布模板请求；发布只读此前保存的版本，不接收覆盖内容。
type HGTemplateWrite struct {
	CategoryID      string                  `json:"categoryId"`           // 平台启用的普通叶子类目。
	ProductType     string                  `json:"productType"`          // 模板所允许的商品类型。
	ExpectedVersion uint32                  `json:"expectedVersion"`      // 最新草稿版本；首次会员模板为 0，实物基础模板为 1。
	Attributes      []HGAttributeDefinition `json:"attributes,omitempty"` // 保存时提交的完整属性定义；发布时省略。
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
	Name   string   `json:"name"`           // 已审核版本中的参数名称。
	Values []string `json:"values"`         // 已转换标准选项文案的参数值。
	Unit   string   `json:"unit,omitempty"` // 可选展示单位，空表示无单位。
}

func hgProductType(kind string) bool { return kind == HGPhysical || kind == HGMembershipCard }

func (a HGAttributeDefinition) hgValueLimit() int {
	if a.MaxValues > 0 {
		return a.MaxValues
	}
	return 1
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
	if len(attributes) > hgMaxTemplateAttrs {
		return false
	}
	ids, names := make(map[string]bool, len(attributes)), make(map[string]bool, len(attributes))
	saleCount := 0
	for _, a := range attributes {
		name := strings.ToLower(a.Name)
		if !hgID(a.ID) || len(a.ID) > 32 || ids[a.ID] || a.ID == "__proto__" || a.ID == "constructor" || a.ID == "prototype" ||
			!hgText(a.Name, 32, true) || names[name] || !hgText(a.Unit, 16, false) ||
			a.MaxLength < 0 || a.MaxLength > 512 || a.MaxValues < 0 || a.MaxValues > hgMaxTemplateValues ||
			len(a.Options) > hgMaxTemplateOptions || len(a.DefaultValues) > a.hgValueLimit() {
			return false
		}
		ids[a.ID], names[name] = true, true
		multi := a.InputType == "multi_select" || a.InputType == "color_select"
		enum := multi || a.InputType == "select"
		switch a.Kind {
		case "basic", "fulfillment":
		case "sale":
			saleCount++
			if saleCount > hgMaxSaleDimensions || !multi {
				return false
			}
		default:
			return false
		}
		switch a.InputType {
		case "text", "textarea", "number", "boolean", "select", "multi_select", "color_select":
		default:
			return false
		}
		if (!multi && (a.MaxValues > 1 || a.AllowCustom)) || (!enum && len(a.Options) != 0) ||
			(enum && (len(a.Options) == 0 && !a.AllowCustom)) || (a.InputType != "number" && (a.Min != nil || a.Max != nil)) ||
			(a.Min != nil && a.Max != nil && *a.Min > *a.Max) {
			return false
		}
		optionIDs, labels := make(map[string]bool, len(a.Options)), make(map[string]bool, len(a.Options))
		for _, o := range a.Options {
			label := strings.ToLower(o.Label)
			if !hgID(o.ID) || len(o.ID) > 32 || optionIDs[o.ID] || !hgText(o.Label, 64, true) || labels[label] {
				return false
			}
			optionIDs[o.ID], labels[label] = true, true
		}
		defaults := make(map[string]bool, len(a.DefaultValues))
		for _, value := range a.DefaultValues {
			label, valid := a.hgLabel(value)
			key := strings.ToLower(label)
			if !valid || defaults[key] {
				return false
			}
			defaults[key] = true
		}
	}
	return true
}

type hgTemplateQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func hgReadTemplate(ctx context.Context, db hgTemplateQuerier, category, kind string, version uint32, admin bool) (HGCategoryTemplate, error) {
	result := HGCategoryTemplate{CategoryID: category, ProductType: kind, Attributes: []HGAttributeDefinition{}}
	query, args := q.HGCommerceTemplateCurrentSQL, []any{category, kind}
	if admin {
		query = q.HGCommerceTemplateLatestSQL
	} else if version != 0 {
		query, args = q.HGCommerceTemplateVersionSQL, append(args, version)
	}
	var raw []byte
	err := db.QueryRowContext(ctx, query, args...).Scan(&result.Version, &result.Published, &raw)
	if err == nil {
		err = json.Unmarshal(raw, &result.Attributes)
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
		return result, nil
	}
	if version != 0 {
		return HGCategoryTemplate{}, ErrHGTemplateChanged
	}
	return HGCategoryTemplate{}, ErrHGTemplateInvalid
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
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommercePublishCategoryPageSQL, after, hgMallCoinCategoryID, hgCategoryPublishSize+1)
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
		var physical, membership bool
		if err = rows.Scan(&item.ID, &item.Name, &item.ParentID, &item.Depth, &item.ImageURL, &item.Path, &physical, &membership); err != nil {
			return HGPublishCategoryPage{}, err
		}
		item.HasTemplate = physical || membership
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
	if admin {
		if err := s.hgReviewAllowed(ctx, user); err != nil {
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
	}
	var leaf string
	if err := s.repo.db.QueryRowContext(ctx, q.HGCommerceTemplateLeafSQL, category).Scan(&leaf); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HGCategoryTemplate{}, ErrHGCategoryNotAllowed
		}
		return HGCategoryTemplate{}, err
	}
	return hgReadTemplate(ctx, s.repo.db, category, kind, version, admin)
}

// HGWriteTemplate 对已批准叶子类目串行分配版本，只允许发布刚保存的最新版本。
func (s *HGService) HGWriteTemplate(ctx context.Context, user string, request HGTemplateWrite, publish bool) (HGCategoryTemplate, error) {
	if err := s.hgReviewAllowed(ctx, user); err != nil {
		return HGCategoryTemplate{}, err
	}
	if !hgID(request.CategoryID) || request.CategoryID == hgMallCoinCategoryID || !hgProductType(request.ProductType) ||
		(publish && len(request.Attributes) != 0) || (!publish && !hgValidTemplateAttributes(request.Attributes)) {
		return HGCategoryTemplate{}, ErrHGTemplateInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	defer tx.Rollback()
	if err = hgValidateCategory(ctx, tx, request.CategoryID); err != nil {
		return HGCategoryTemplate{}, err
	}
	latest, err := hgReadTemplate(ctx, tx, request.CategoryID, request.ProductType, 0, true)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	if latest.Version != request.ExpectedVersion {
		return HGCategoryTemplate{}, ErrHGTemplateChanged
	}
	if publish {
		if latest.Published || latest.Version == 0 {
			return HGCategoryTemplate{}, ErrHGTemplateChanged
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceTemplatePublishSQL, latest.CategoryID, latest.ProductType, latest.Version)); err != nil {
			return HGCategoryTemplate{}, err
		}
		latest.Published = true
	} else {
		if latest.Version == math.MaxUint32 {
			return HGCategoryTemplate{}, ErrHGTemplateChanged
		}
		latest.Version++
		latest.Published = false
		latest.Attributes = append([]HGAttributeDefinition{}, request.Attributes...)
		raw, marshalErr := json.Marshal(latest.Attributes)
		if marshalErr != nil {
			return HGCategoryTemplate{}, ErrHGTemplateInvalid
		}
		if _, err = tx.ExecContext(ctx, q.HGCommerceTemplateSaveSQL, latest.CategoryID, latest.ProductType, latest.Version, raw, user); err != nil {
			return HGCategoryTemplate{}, err
		}
	}
	return latest, tx.Commit()
}
