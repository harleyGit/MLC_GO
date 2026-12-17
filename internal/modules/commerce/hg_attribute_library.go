package commerce

import (
	commerceevents "MLC_GO/internal/events/commerce"
	q "MLC_GO/internal/pkg/mysql/queries"
	p "MLC_GO/internal/pkg/permission"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
)

const (
	hgLibraryPageSize = 20  // 库列表最多返回 20 条；多取一条判断有无后续页。
	hgLibraryRefsSize = 100 // 当前直接引用列表每页最多 100 类目；列表计数超过 100 返回 101。
)

var hgErrAttributeSKUInUse = errors.New("当前类目模板仍将该属性用作销售规格")

// HGStandardAttributeOption 是公共属性标准值；同一属性内 ID 永久保留。
type HGStandardAttributeOption struct {
	ID      string `json:"id"`      // 稳定选项 ID，最多 32 位安全 ASCII。
	Label   string `json:"label"`   // 显示名，最多 64 字符，仅影响新编译模板。
	Hex     string `json:"hex"`     // 可选颜色辅助展示；空或 #RRGGBB。
	Enabled bool   `json:"enabled"` // false 只停用，不删除标识或影响已发布快照。
}

// HGAttributeLibraryItem 是运维字典维护及模板选材协议；不包含类目角色、必填或商家实际填写值。
type HGAttributeLibraryItem struct {
	ID             string                      `json:"attributeId,omitempty"`    // 服务端分配；编辑时必须传。
	Code           string                      `json:"code"`                     // 全局唯一的小写业务码；创建后不可修改。
	Name           string                      `json:"name"`                     // 公共显示名称，1–32 字符。
	GroupCode      string                      `json:"groupCode"`                // 运维分组编码，由平台字典提供。
	DataType       string                      `json:"dataType"`                 // 固定语义类型，创建后不可更换。
	UnitDimension  string                      `json:"unitDimension"`            // 计量量纲，创建后不可更换；非计量为空。
	DefaultUnit    string                      `json:"defaultUnit"`              // 计量默认单位；非计量为空。
	Description    string                      `json:"description"`              // 纯文本说明，最多 512 字符。
	DefaultValues  []string                    `json:"defaultValues"`            // 初始建议值，最多20；枚举为启用的标准 ID。
	Enabled        bool                        `json:"enabled"`                  // false 表示停用；保留历史用途。
	SKUCapable     *bool                       `json:"skuCapable,omitempty"`     // 销售规格能力；旧请求未传时沿用现值或类型默认。
	FilterCapable  *bool                       `json:"filterCapable,omitempty"`  // 公开搜索筛选能力；旧请求未传时沿用现值或类型默认。
	ValuePolicy    *HGAttributeValuePolicy     `json:"valuePolicy,omitempty"`    // 允许的取值能力；旧客户端省略时保留现有设置。
	Version        uint32                      `json:"version"`                  // 编辑或删除时匹配当前值；创建传 0 或省略。
	OptionCount    int                         `json:"optionCount,omitempty"`    // 列表的启用标准值数，只读摘要。
	ReferenceCount int                         `json:"referenceCount,omitempty"` // 列表直接引用类目数，只读；101 代表超过 100。
	Options        []HGStandardAttributeOption `json:"options,omitempty"`        // 详情和写入提供全量；遗漏的旧值会软停用。
}

// HGAttributeLibraryFilter 是公共属性页的额外精确查询条件。
type HGAttributeLibraryFilter struct {
	GroupCode string // 分组编码，空为全部。
	DataType  string // 字典语义类型，空为全部。
	Disabled  bool   // true 只查已停用项，不能与仅启用同时使用。
}

// HGAttributeTemplateReference 是公共属性当前直接引用的类目摘要。
type HGAttributeTemplateReference struct {
	CategoryID string `json:"categoryId"` // 类目业务 ID，同时作为游标。
	Name       string `json:"name"`       // 类目显示名称。
	Sale       bool   `json:"sale"`       // 任一有效版本以销售规格引用时为 true。
}

// HGAttributeTemplateReferencePage 按类目 ID 读取当前引用，避免全量展开。
type HGAttributeTemplateReferencePage struct {
	List       []HGAttributeTemplateReference `json:"list"`       // 当前页，空列表序列化为数组。
	NextCursor string                         `json:"nextCursor"` // 后续页起点；无下页为空。
}

// HGAttributeLibraryPage 使用属性编码游标，避免 COUNT 和深分页。
type HGAttributeLibraryPage struct {
	List       []HGAttributeLibraryItem `json:"list"`       // 字典当前页，永远为数组。
	NextCursor string                   `json:"nextCursor"` // 最后一条编码；无后页为空。
}

// HGAttributeGroup 是管理页的公共属性分组，不代表模板角色。
type HGAttributeGroup struct {
	Code string `json:"code"` // 稳定分组编码。
	Name string `json:"name"` // 显示文案。
}

func (s *HGService) hgAttributeAccess(ctx context.Context, actor string, code p.HGPermission) error {
	if actor == "" || s.reviewer == nil {
		return ErrHGForbidden
	}
	allowed, err := s.reviewer.HasAssetPermission(ctx, actor, string(code))
	if err != nil {
		return err
	}
	if !allowed {
		return ErrHGForbidden
	}
	return nil
}

func hgScanAttribute(row interface{ Scan(...any) error }, summary bool) (HGAttributeLibraryItem, error) {
	var item HGAttributeLibraryItem
	var defaults, valuePolicy []byte
	fields := []any{&item.ID, &item.Code, &item.Name, &item.GroupCode, &item.DataType, &item.UnitDimension,
		&item.DefaultUnit, &item.Description, &defaults, &item.Enabled, &item.Version, &item.SKUCapable, &item.FilterCapable, &valuePolicy}
	if summary {
		fields = append(fields, &item.OptionCount, &item.ReferenceCount)
	}
	if err := row.Scan(fields...); err != nil {
		return item, err
	}
	if len(valuePolicy) != 0 {
		if err := json.Unmarshal(valuePolicy, &item.ValuePolicy); err != nil {
			return item, err
		}
	}
	item.hgResolveCapabilities()
	return item, json.Unmarshal(defaults, &item.DefaultValues)
}

// hgResolveCapabilities 保留旧客户端及历史字典的类型默认，显式 false 不会被覆盖。
func (item *HGAttributeLibraryItem) hgResolveCapabilities() {
	if item.SKUCapable == nil {
		value := hgEnumAttribute(item.DataType)
		item.SKUCapable = &value
	}
	if item.FilterCapable == nil {
		value := item.DataType != "media"
		item.FilterCapable = &value
	}
}

type hgAttributeQuerier interface {
	hgTemplateQuerier
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func hgReadAttribute(ctx context.Context, db hgAttributeQuerier, query, key string) (HGAttributeLibraryItem, error) {
	item, err := hgScanAttribute(db.QueryRowContext(ctx, query, key), false)
	if err != nil {
		return item, err
	}
	rows, err := db.QueryContext(ctx, q.HGCommerceLibraryOptionsSQL, item.ID)
	if err != nil {
		return item, err
	}
	defer rows.Close()
	for rows.Next() {
		var option HGStandardAttributeOption
		if err = rows.Scan(&option.ID, &option.Label, &option.Hex, &option.Enabled); err != nil {
			return item, err
		}
		item.Options = append(item.Options, option)
	}
	if len(item.Options) > hgMaxTemplateOptions {
		return item, ErrHGAttributeInvalid
	}
	return item, rows.Err()
}

// HGAttributeLibraryPage 查询已授权活动管理员可见的有界字典页；关键词为名称或编码前缀。
func (s *HGService) HGAttributeLibraryPage(ctx context.Context, actor, after, keyword string, enabledOnly bool) (HGAttributeLibraryPage, error) {
	return s.HGFilteredAttributeLibraryPage(ctx, actor, after, keyword, enabledOnly, HGAttributeLibraryFilter{})
}

// HGFilteredAttributeLibraryPage 在原有稳定编码游标上查询分组、语义类型和启停状态。
func (s *HGService) HGFilteredAttributeLibraryPage(ctx context.Context, actor, after, keyword string, enabledOnly bool, filter HGAttributeLibraryFilter) (HGAttributeLibraryPage, error) {
	if err := s.hgAttributeAccess(ctx, actor, p.HGMallAttributeRead); err != nil {
		return HGAttributeLibraryPage{}, err
	}
	if (after != "" && !hgAttributeCode.MatchString(after)) || !hgText(keyword, 32, false) ||
		(filter.GroupCode != "" && !hgAttributeCode.MatchString(filter.GroupCode)) ||
		(filter.DataType != "" && (!hgAttributeCode.MatchString(filter.DataType) || len(filter.DataType) > 16)) ||
		(enabledOnly && filter.Disabled) {
		return HGAttributeLibraryPage{}, ErrHGInvalid
	}
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword) + "%"
	codePattern := strings.ToLower(escaped)
	isASCII := strings.IndexFunc(keyword, func(c rune) bool { return c > 127 }) < 0
	if !isASCII {
		codePattern = "" // 不能把中文参数绑定到 ASCII 编码列；中文只走名称条件。
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceLibraryPageSQL, after, enabledOnly, keyword, isASCII, codePattern, escaped,
		filter.GroupCode, filter.GroupCode, filter.DataType, filter.DataType, filter.Disabled)
	if err != nil {
		return HGAttributeLibraryPage{}, err
	}
	defer rows.Close()
	out := HGAttributeLibraryPage{List: make([]HGAttributeLibraryItem, 0, hgLibraryPageSize)}
	for rows.Next() {
		if len(out.List) == hgLibraryPageSize {
			out.NextCursor = out.List[hgLibraryPageSize-1].Code
			break
		}
		item, err := hgScanAttribute(rows, true)
		if err != nil {
			return HGAttributeLibraryPage{}, err
		}
		out.List = append(out.List, item)
	}
	return out, rows.Err()
}

// HGAttributeTemplateReferences 仅向拥有字典读取权限的用户返回有界的类目引用。
func (s *HGService) HGAttributeTemplateReferences(ctx context.Context, actor, id, after string) (HGAttributeTemplateReferencePage, error) {
	if err := s.hgAttributeAccess(ctx, actor, p.HGMallAttributeRead); err != nil {
		return HGAttributeTemplateReferencePage{}, err
	}
	if !hgID(id) || len(id) > 32 || (after != "" && !hgID(after)) {
		return HGAttributeTemplateReferencePage{}, ErrHGInvalid
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceLibraryReferencesSQL, id, after)
	if err != nil {
		return HGAttributeTemplateReferencePage{}, err
	}
	defer rows.Close()
	page := HGAttributeTemplateReferencePage{List: make([]HGAttributeTemplateReference, 0, hgLibraryRefsSize)}
	for rows.Next() {
		if len(page.List) == hgLibraryRefsSize {
			page.NextCursor = page.List[hgLibraryRefsSize-1].CategoryID
			break
		}
		var row HGAttributeTemplateReference
		if err := rows.Scan(&row.CategoryID, &row.Name, &row.Sale); err != nil {
			return HGAttributeTemplateReferencePage{}, err
		}
		page.List = append(page.List, row)
	}
	return page, rows.Err()
}

// HGAttributeLibraryDetail 现行定义和选项由同一个只读快照加载，确保编辑页回填同一版本。
func (s *HGService) HGAttributeLibraryDetail(ctx context.Context, actor, id string) (HGAttributeLibraryItem, error) {
	if err := s.hgAttributeAccess(ctx, actor, p.HGMallAttributeRead); err != nil {
		return HGAttributeLibraryItem{}, err
	}
	if !hgID(id) || len(id) > 32 {
		return HGAttributeLibraryItem{}, ErrHGInvalid
	}
	// 开启一个只读数据库事务
	// BeginTx()	开启一个数据库事务
	// sql.TxOptions	数据库事务配置
	// ReadOnly: true	指定事务为只读事务
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HGAttributeLibraryItem{}, err
	}
	defer tx.Rollback()
	item, err := hgReadAttribute(ctx, tx, q.HGCommerceLibraryGetSQL, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return item, err
}

// HGAttributeGroups 读取已登记的分组上限 50 项，不能经属性接口写入分组编码。
func (s *HGService) HGAttributeGroups(ctx context.Context, actor string) ([]HGAttributeGroup, error) {
	if err := s.hgAttributeAccess(ctx, actor, p.HGMallAttributeRead); err != nil {
		return nil, err
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceLibraryGroupsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]HGAttributeGroup, 0, 8)
	for rows.Next() {
		var group HGAttributeGroup
		if err = rows.Scan(&group.Code, &group.Name); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// hgValidLibraryItem 商城商品属性库的数据合法性校验函数。它负责检查商品属性的基本信息、数据类型、计量单位、可选项、默认值是否合法，防止不符合业务规范的数据进入后续业务流程
//
//	@param a
//	@return bool
func hgValidLibraryItem(a HGAttributeLibraryItem) bool {
	/*
	   Code	属性编码格式是否合法
	   GroupCode	属性分组编码是否合法
	   Name	属性名称是否合法，限制参数为 32
	   Description	属性描述是否合法，限制参数为 512
	   OptionCount	必须为 0
	   Options	可选项数量不能超过上限
	   DefaultValues	默认值数量不能超过上限
	*/
	if !hgAttributeCode.MatchString(a.Code) || !hgAttributeCode.MatchString(a.GroupCode) ||
		!hgText(a.Name, 32, true) || !hgLongText(a.Description, 512) || a.OptionCount != 0 || a.ReferenceCount != 0 ||
		(a.SKUCapable != nil && *a.SKUCapable && !hgEnumAttribute(a.DataType) &&
			!(a.DataType == "measurement" && a.ValuePolicy != nil && a.ValuePolicy.Mode == hgTypedValue)) ||
		(a.FilterCapable != nil && *a.FilterCapable && a.DataType == "media") ||
		len(a.Options) > hgMaxTemplateOptions || len(a.DefaultValues) > hgMaxTemplateValues ||
		!hgValidValuePolicy(a.ValuePolicy, a.DataType, a.UnitDimension, a.DefaultUnit) {
		return false
	}
	// 校验数据类型和计量单位
	switch a.DataType {
	case "measurement":
		// 允许配置计量单位，并且单位必须与计量维度匹配
		if !hgCompatibleAttributeUnit(a.UnitDimension, a.DefaultUnit) {
			return false
		}
	case "string", "integer", "decimal", "boolean", "enum", "date", "reference", "media", "object":
		if a.UnitDimension != "" || a.DefaultUnit != "" {
			return false
		}
	default:
		return false
	}
	// 如果不是枚举类属性：不允许设置可选项；最多只能设置一个默认值
	if !hgEnumAttribute(a.DataType) && (len(a.Options) > 0 || len(a.DefaultValues) > 1) {
		return false
	}
	// 校验可选项是否合法、重复
	options := make(map[string]bool, len(a.Options)) //可选项 ID,是否启用
	labels := make(map[string]bool, len(a.Options))  // 可选项名称（小写）,是否已经存在
	for _, item := range a.Options {
		label := strings.ToLower(item.Label)
		if !hgID(item.ID) || len(item.ID) > 32 || !hgText(item.Label, 64, true) ||
			(item.Hex != "" && !hgAttributeHex.MatchString(item.Hex)) || labels[label] {
			return false
		}
		if _, duplicate := options[item.ID]; duplicate {
			return false
		}
		options[item.ID], labels[label] = item.Enabled, true
	}
	defaults := make(map[string]bool, len(a.DefaultValues))
	for _, value := range a.DefaultValues {
		valid := options[value]
		if !hgEnumAttribute(a.DataType) {
			valid = hgTypedAttributeValue(a.DataType, a.UnitDimension, value, 512, true)
			if a.ValuePolicy != nil && len(a.ValuePolicy.AllowedUnits) != 0 {
				_, unit, _ := strings.Cut(value, " ")
				valid = valid && slices.Contains(a.ValuePolicy.AllowedUnits, unit)
			}
		}
		if !valid || defaults[value] {
			return false
		}
		defaults[value] = true
	}
	return true
}

func hgSameLibraryItem(old, proposed HGAttributeLibraryItem) bool {
	proposed.Version, proposed.ID = old.Version, old.ID
	return reflect.DeepEqual(old, proposed)
}

// HGWriteAttributeLibrary 在属性行锁下维护一组字典选项与同事务审计；发布快照不受此写入影响。
func (s *HGService) HGWriteAttributeLibrary(ctx context.Context, actor string, input HGAttributeLibraryItem, create bool) (HGAttributeLibraryItem, error) {
	permission := p.HGMallAttributeUpdate
	if create {
		permission = p.HGMallAttributeCreate
	}
	if err := s.hgAttributeAccess(ctx, actor, permission); err != nil {
		return HGAttributeLibraryItem{}, err
	}
	if !hgValidLibraryItem(input) || (create && (input.Version != 0 || input.ID != "")) ||
		(!create && (!hgID(input.ID) || len(input.ID) > 32 || input.Version == 0)) {
		return HGAttributeLibraryItem{}, ErrHGAttributeInvalid
	}
	if input.DefaultValues == nil {
		input.DefaultValues = []string{}
	}
	if len(input.Options) == 0 {
		input.Options = nil
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return HGAttributeLibraryItem{}, err
	}
	defer tx.Rollback()
	var before HGAttributeLibraryItem
	action := commerceevents.HGAttributeCreatedEvent
	if create {
		input.hgResolveCapabilities()
		before, err = hgReadAttribute(ctx, tx, q.HGCommerceLibraryCodeLockSQL, input.Code)
		if err == nil {
			if before.Version == 1 && hgSameLibraryItem(before, input) {
				return before, nil
			}
			return HGAttributeLibraryItem{}, ErrHGConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return HGAttributeLibraryItem{}, err
		}
		input.ID, input.Version = util.GenerateBusinessID("ATTR"), 1
	} else {
		action = commerceevents.HGAttributeUpdatedEvent
		before, err = hgReadAttribute(ctx, tx, q.HGCommerceLibraryLockSQL, input.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return HGAttributeLibraryItem{}, hgerrors.New(hgerrors.HGCommonNotFound)
		}
		if err != nil {
			return HGAttributeLibraryItem{}, err
		}
		if input.Code != before.Code || input.DataType != before.DataType || input.UnitDimension != before.UnitDimension {
			return HGAttributeLibraryItem{}, ErrHGConflict // 语义变化必须另建稳定 ID，不能重用旧 SKU 属性。
		}
		if input.SKUCapable == nil {
			input.SKUCapable = before.SKUCapable
		}
		if input.FilterCapable == nil {
			input.FilterCapable = before.FilterCapable
		}
		if input.ValuePolicy == nil {
			input.ValuePolicy = before.ValuePolicy
		}
		seen := make(map[string]bool, len(input.Options))
		for _, option := range input.Options {
			seen[option.ID] = true
		}
		for _, option := range before.Options {
			if !seen[option.ID] {
				option.Enabled = false
				input.Options = append(input.Options, option)
			}
		}
		if !hgValidLibraryItem(input) {
			return HGAttributeLibraryItem{}, ErrHGAttributeInvalid
		}
		if hgSameLibraryItem(before, input) && (input.Version == before.Version || input.Version == before.Version-1) {
			return before, nil
		}
		if input.Version != before.Version || before.Version == math.MaxUint32 {
			return HGAttributeLibraryItem{}, ErrHGConflict
		}
		if *before.SKUCapable && !*input.SKUCapable {
			var inUse bool
			if err = tx.QueryRowContext(ctx, q.HGCommerceLibrarySKUInUseSQL, input.ID).Scan(&inUse); err != nil {
				return HGAttributeLibraryItem{}, err
			}
			if inUse {
				return HGAttributeLibraryItem{}, hgErrAttributeSKUInUse
			}
		}
		input.Version++
	}
	var groupExists bool
	if err = tx.QueryRowContext(ctx, q.HGCommerceLibraryGroupExistsSQL, input.GroupCode).Scan(&groupExists); err != nil {
		return HGAttributeLibraryItem{}, err
	}
	if !groupExists {
		return HGAttributeLibraryItem{}, ErrHGAttributeInvalid
	}
	defaults, _ := json.Marshal(input.DefaultValues)
	var valuePolicy any // SQL NULL 表示尚未配置新协议的旧字典项。
	if input.ValuePolicy != nil {
		valuePolicy, _ = json.Marshal(input.ValuePolicy)
	}
	if create {
		_, err = tx.ExecContext(ctx, q.HGCommerceLibraryInsertSQL, input.ID, input.Code, input.Name, input.GroupCode, input.DataType,
			input.UnitDimension, input.DefaultUnit, input.Description, defaults, input.Enabled, input.SKUCapable, input.FilterCapable, valuePolicy)
	} else {
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceLibraryUpdateSQL, input.Name, input.GroupCode, input.DefaultUnit,
			input.Description, defaults, input.Enabled, input.SKUCapable, input.FilterCapable, valuePolicy, input.ID, before.Version))
	}
	if err != nil {
		return HGAttributeLibraryItem{}, hgDBError(err)
	}
	if len(input.Options) > 0 {
		options, _ := json.Marshal(input.Options)
		if _, err = tx.ExecContext(ctx, q.HGCommerceLibraryOptionsSaveSQL, input.ID, options); err != nil {
			return HGAttributeLibraryItem{}, hgDBError(err)
		}
	}
	if err = s.repo.hgCommerceAdminAudit(ctx, tx, actor, action, input.ID,
		map[string]any{"before": before, "after": input}); err != nil {
		return HGAttributeLibraryItem{}, err
	}
	if !slices.Equal(before.Options, input.Options) {
		// 定义保存与标准值变更各留独立信号；审计明细已在定义记录保存，不重复存选项内容。
		if err = s.repo.hgCommerceAdminAudit(ctx, tx, actor, commerceevents.HGAttributeOptionsEvent, input.ID,
			map[string]any{"version": input.Version, "previousVersion": before.Version}); err != nil {
			return HGAttributeLibraryItem{}, err
		}
	}
	return input, tx.Commit()
}

// HGDisableAttributeLibrary 软删除字典项；发布中的草稿可被重新编辑，已发布模板继续使用旧快照。
func (s *HGService) HGDisableAttributeLibrary(ctx context.Context, actor, id string, version uint32) error {
	if err := s.hgAttributeAccess(ctx, actor, p.HGMallAttributeUpdate); err != nil {
		return err
	}
	if !hgID(id) || len(id) > 32 || version == 0 {
		return ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := hgScanAttribute(tx.QueryRowContext(ctx, q.HGCommerceLibraryLockSQL, id), false)
	if errors.Is(err, sql.ErrNoRows) {
		return hgerrors.New(hgerrors.HGCommonNotFound)
	}
	if err != nil {
		return err
	}
	if !item.Enabled && (version == item.Version || version == item.Version-1) {
		return nil
	}
	if version != item.Version || item.Version == math.MaxUint32 {
		return ErrHGConflict
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceLibraryDisableSQL, id, version)); err != nil {
		return err
	}
	if err = s.repo.hgCommerceAdminAudit(ctx, tx, actor, commerceevents.HGAttributeDisabledEvent, id,
		map[string]any{"previousVersion": version, "version": version + 1}); err != nil {
		return err
	}
	return tx.Commit()
}
