package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const hgMaxSKUs = 500 // 单商品结构化 SKU 上限；旧协议仍限制为 200。

// HGSpecPair 是商家草稿和历史快照的选值协议，保存时解析为对应商品的规格实例。
type HGSpecPair struct {
	AttributeID string `json:"attributeId"` // 对应模板的销售属性 ID。
	ValueID     string `json:"valueId"`     // 标准/别名使用标准 ID，私有值使用 cv_ ID，计量值为数值及单位；custom: 为旧协议。
}

// HGGenerateSpecHash 计算旧选值协议的兼容哈希，保留历史 SKU 编码及旧客户端的查询键。
func HGGenerateSpecHash(specs []HGSpecPair) ([32]byte, error) {
	return hgDraftSpecHash(specs, nil)
}

func hgDraftSpecHash(specs []HGSpecPair, definitions map[string]HGAttributeDefinition) ([32]byte, error) {
	normalized := make([]HGSpecPair, len(specs))
	copy(normalized, specs)
	slices.SortFunc(normalized, func(a, b HGSpecPair) int { return strings.Compare(a.AttributeID, b.AttributeID) })
	for i := range normalized {
		p := &normalized[i]
		if !hgID(p.AttributeID) || len(p.AttributeID) > 32 || (i > 0 && normalized[i-1].AttributeID == p.AttributeID) {
			return [32]byte{}, ErrHGAttributeInvalid
		}
		if a := definitions[p.AttributeID]; hgTypedSaleMeasurement(a) {
			value, typed := hgSpecInputIdentity(a, p.ValueID)
			if _, valid := a.hgLabel(p.ValueID); typed == nil || !valid {
				return [32]byte{}, ErrHGAttributeInvalid
			}
			p.ValueID = value
		} else if label, custom := strings.CutPrefix(p.ValueID, hgCustomSpecPrefix); custom {
			if !hgText(label, 64, true) {
				return [32]byte{}, ErrHGAttributeInvalid
			}
			p.ValueID = hgCustomSpecPrefix + strings.ToLower(label)
		} else if !hgID(p.ValueID) || len(p.ValueID) > 32 {
			return [32]byte{}, ErrHGAttributeInvalid
		}
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

func hgValidateStructuredDraft(d HGDraftInput, editing bool) error {
	if !hgID(d.CategoryID) || d.CategoryID == hgMallCoinCategoryID || !hgProductType(d.ProductType) {
		return hgPublishIssue("category", "categoryId", "请选择有效的经营类目和商品类型。", ErrHGTemplateInvalid)
	}
	galleryMax := 5
	if d.Presentation != nil {
		galleryMax = hgPublishGalleryMax
	}
	if editing != (d.ExpectedVersion != 0) {
		return ErrHGInvalid
	}
	if !hgText(d.Title, 120, true) {
		return hgPublishIssue("basic", "title", "请填写有效的商品名称。", ErrHGInvalid)
	}
	if !hgText(d.Subtitle, 200, false) {
		return hgPublishIssue("basic", "subtitle", "商品副标题不符合文本限制。", ErrHGInvalid)
	}
	if !hgLongText(d.Description, 4096) {
		return hgPublishIssue("description", "description", "商品介绍不符合文本限制。", ErrHGInvalid)
	}
	if len(d.ImageURLs) < 1 || len(d.ImageURLs) > galleryMax {
		return hgPublishIssue("media", "imageURLs", "请在使用范围内添加有效轮播图片。", ErrHGInvalid)
	}
	if len(d.SKUs) == 0 {
		return hgPublishIssue("skus", "skus", "请保留至少一款销售规格。", ErrHGInvalid)
	}
	if len(d.SKUs) > hgMaxSKUs {
		return hgerrors.New(hgerrors.HGMallSKULimitExceeded)
	}
	if len(d.Attributes) > hgMaxTemplateAttrs || (d.CustomSpecs != nil &&
		(len(d.CustomSpecs.Dimensions) > hgMaxSaleDimensions || len(d.CustomSpecs.Values) > hgMaxSaleDimensions*hgMaxTemplateValues)) {
		return ErrHGAttributeInvalid
	}
	images := make(map[string]bool, len(d.ImageURLs))
	for _, url := range d.ImageURLs {
		if url == "" || len(url) > 1024 || images[url] {
			return hgPublishIssue("media", "imageURLs", "轮播图片不可为空或重复。", ErrHGInvalid)
		}
		images[url] = true
	}
	for index, sku := range d.SKUs {
		if len(sku.SpecPairs) > hgMaxSaleDimensions {
			return hgerrors.New(hgerrors.HGMallSKULimitExceeded)
		}
		var field, message string
		switch {
		case (sku.SKUCode != "" && !hgID(sku.SKUCode)) || len(sku.Specs) != 0:
			field, message = "skuCode", "商家编码或销售规格格式不正确。"
		case sku.PriceCent < 1 || sku.PriceCent > 1000000000:
			field, message = "priceCent", "SKU 单买价超出允许范围。"
		case sku.GroupPriceCent != nil && (*sku.GroupPriceCent < 1 || *sku.GroupPriceCent > sku.PriceCent):
			field, message = "groupPriceCent", "拼单价须大于零，且不高于单买价。"
		case sku.InitialStock < 0 || sku.InitialStock > 100000:
			field, message = "initialStock", "初始库存须为 0–100000 件。"
		case d.Presentation == nil && sku.ImageURL != "" && !images[sku.ImageURL]:
			field, message = "imageURL", "规格图片须使用已授权的商品图。"
		}
		if field != "" {
			return hgPublishIssue("skus", fmt.Sprintf("skus[%d].%s", index, field), message, ErrHGInvalid)
		}
		if d.ProductType == HGMembershipCard {
			if !hgID(sku.MembershipPlanID) || sku.GroupPriceCent != nil || sku.MembershipPlanVersion == 0 {
				return hgPublishIssue("skus", fmt.Sprintf("skus[%d].membershipPlanId", index), "请核对会员权益版本；会员卡不支持拼单。", hgMembershipError())
			}
		} else if sku.MembershipPlanID != "" || sku.MembershipPlanVersion != 0 {
			return ErrHGTemplateInvalid
		}
	}
	_, err := hgValidatePresentation(d)
	return err
}

// hgSKURevision 是批量 JSON_TABLE 写入的内部协议；哈希和显示规格只能由服务端生成。
type hgSKURevision struct {
	ID           string            `json:"id"`                    // 跨版本稳定 SKU ID，老库存按 Code 对应。
	Code         string            `json:"code"`                  // 商家编码，不能为另一组合复用。
	Hash         string            `json:"hash"`                  // 旧选值哈希，兼容历史身份及自动编码。
	Specs        map[string]string `json:"specs"`                 // 由模板转换出的展示规格。
	Pairs        []HGSpecPair      `json:"pairs"`                 // 兼容快照中的选值及当前版本展示顺序。
	FilterPairs  []HGSpecPair      `json:"filterPairs,omitempty"` // 同一 SKU 的额外标准映射；不参与身份哈希。
	Price        int64             `json:"price"`                 // 单买价，人民币分。
	GroupPrice   *int64            `json:"groupPrice"`            // 拼单价，人民币分；nil 为未配置。
	Stock        int64             `json:"stock"`                 // 初始库存，已存在的权威库存保持不变。
	Image        string            `json:"image"`                 // 授权后的 SKU 图片 URL；空为无专属图。
	Plan         string            `json:"plan"`                  // 已选择的会员权益方案；实物为空。
	PlanVersion  uint32            `json:"planVersion"`           // 固定权益版本；实物为 0。
	InstanceRefs []hgSpecValueRef  `json:"-"`                     // 本版本关系表引用；不混入原始选值快照。
	MatchHash    string            `json:"-"`                     // 属性和实例 ID 组成匹配键的 SHA-256 十六进制值。
}

// hgBuildStructuredVersion 校验必填、可选值与规格矩阵；允许只保存实际销售的组合。
func hgBuildStructuredVersion(d HGDraftInput, t HGCategoryTemplate) ([]HGAttributeDisplay, []hgSKURevision, error) {
	if t.MaxSKUCount != 0 && len(d.SKUs) > t.MaxSKUCount {
		return nil, nil, ErrHGAttributeInvalid
	}
	if t.DisableSaleDimensions && (len(d.SKUs) != 1 || len(d.SKUs[0].SpecPairs) != 0 ||
		(d.CustomSpecs != nil && len(d.CustomSpecs.Dimensions) != 0)) {
		return nil, nil, hgPublishIssue("skus", "skus", "类目已关闭销售规格，只允许一个默认 SKU。", ErrHGAttributeInvalid)
	}
	ordered, privateValues, err := hgProductCustomSpecs(t, d.CustomSpecs)
	if err != nil {
		return nil, nil, err
	}
	if !hgTemplateDimensionLimit(ordered, t.MaxSaleDimensions) {
		return nil, nil, ErrHGAttributeInvalid
	}
	definitions := make(map[string]HGAttributeDefinition, len(ordered))
	for _, a := range ordered {
		definitions[a.ID] = a
	}
	attributes := make(map[string][]string, len(d.Attributes))
	rawValues := make(map[string][]string, len(ordered))
	for _, attr := range d.Attributes {
		a, ok := definitions[attr.AttributeID]
		if !ok || a.Kind == "sale" || attributes[attr.AttributeID] != nil || len(attr.Values) < max(1, a.MinValues) || len(attr.Values) > a.hgValueLimit() {
			if ok && a.Kind != "sale" {
				return nil, nil, hgPublishIssue("attributes", "attributes."+a.ID, "请核对属性选择数量："+a.Name, ErrHGAttributeInvalid)
			}
			return nil, nil, ErrHGAttributeInvalid
		}
		labels := make([]string, 0, len(attr.Values))
		for _, value := range attr.Values {
			label, valid := a.hgLabel(value)
			if custom, ok := privateValues[HGSpecPair{AttributeID: a.ID, ValueID: value}]; ok {
				label, valid = custom.Label, true
			}
			if !valid || (a.DataType == "media" && !slices.Contains(d.ImageURLs, value)) ||
				slices.ContainsFunc(labels, func(existing string) bool { return strings.EqualFold(existing, label) }) {
				hgMessage := "请核对属性取值或格式：" + a.Name
				if !valid && a.DataType == "measurement" {
					hgMessage = fmt.Sprintf("请核对计量属性「%s」：按「数值 单位」填写（例如 6.3 %s），并符合类目规定的单位和范围。", a.Name, a.Unit)
				}
				return nil, nil, hgPublishIssue("attributes", "attributes."+a.ID, hgMessage, ErrHGAttributeInvalid)
			}
			labels = append(labels, label)
		}
		attributes[a.ID] = labels
		rawValues[a.ID] = attr.Values
	}
	// 声明式条件作用于整件商品选用的维度值；至多 500×5 对，不从隐藏值触发其它规则。
	for _, sku := range d.SKUs {
		for _, pair := range sku.SpecPairs {
			if definitions[pair.AttributeID].Kind != "sale" {
				return nil, nil, ErrHGAttributeInvalid
			}
			vals := rawValues[pair.AttributeID]
			if !slices.Contains(vals, pair.ValueID) {
				if len(vals) == hgMaxTemplateValues {
					return nil, nil, ErrHGAttributeInvalid
				}
				rawValues[pair.AttributeID] = append(vals, pair.ValueID)
			}
		}
	}
	// 新策略按已校验标准映射求值；原始实例 ID 留给显示、规格校验与成交哈希。
	hgConditionValues := make(map[string][]string, len(rawValues))
	for id, values := range rawValues {
		hgConditionValues[id] = values
		if definitions[id].ValuePolicy != nil {
			hgConditionValues[id] = slices.Clone(values)
			for i, value := range values {
				if canonical := privateValues[HGSpecPair{AttributeID: id, ValueID: value}].CanonicalID; canonical != "" {
					hgConditionValues[id][i] = canonical
				}
			}
		}
	}
	active := hgAttributesActive(definitions, hgConditionValues)
	display := make([]HGAttributeDisplay, 0, len(attributes))
	dimensions := make([]HGAttributeDefinition, 0, hgMaxSaleDimensions)
	for _, a := range ordered {
		state := active[a.ID]
		if !state.visible {
			if len(rawValues[a.ID]) != 0 {
				return nil, nil, ErrHGAttributeInvalid
			}
			continue
		}
		if a.Kind == "sale" {
			a.Required = state.required
			dimensions = append(dimensions, a)
		} else if labels := attributes[a.ID]; len(labels) != 0 {
			unit := a.Unit
			if a.DataType == "measurement" {
				unit = "" // 单位已包含在规范化输入中，不重复追加。
			}
			display = append(display, HGAttributeDisplay{Group: a.DisplayGroup, Name: a.Name, Values: labels, Unit: unit, Hidden: a.Hidden, Media: a.DataType == "media"})
		} else if state.required {
			return nil, nil, hgPublishIssue("attributes", "attributes."+a.ID, "请填写必填属性："+a.Name, ErrHGAttributeRequired)
		}
	}
	rows := make([]hgSKURevision, 0, len(d.SKUs))
	seen := make(map[[32]byte]bool, len(d.SKUs))
	dimensionValues := make(map[string]map[string]string, len(dimensions))
	for i, input := range d.SKUs {
		ids := make(map[string]string, len(input.SpecPairs))
		for _, pair := range input.SpecPairs {
			def, ok := definitions[pair.AttributeID]
			if !ok || def.Kind != "sale" || ids[pair.AttributeID] != "" || pair.ValueID == "" {
				return nil, nil, ErrHGAttributeInvalid
			}
			ids[pair.AttributeID] = pair.ValueID
		}
		row := hgSKURevision{
			Code: input.SKUCode, Specs: make(map[string]string, len(ids)), Pairs: make([]HGSpecPair, 0, len(ids)),
			Price: input.PriceCent, GroupPrice: input.GroupPriceCent, Stock: input.InitialStock,
			Image: input.ImageURL, Plan: input.MembershipPlanID, PlanVersion: input.MembershipPlanVersion,
		}
		for _, a := range dimensions {
			value := ids[a.ID]
			if a.Required && value == "" {
				return nil, nil, hgPublishIssue("skus", fmt.Sprintf("skus[%d].specPairs", i), "请选择必填销售规格："+a.Name, ErrHGAttributeRequired)
			}
			if value == "" {
				if i > 0 && dimensionValues[a.ID] != nil {
					return nil, nil, ErrHGAttributeInvalid
				}
				continue
			}
			pair := HGSpecPair{AttributeID: a.ID, ValueID: value}
			custom, private := privateValues[pair]
			label, valid := a.hgLabel(value)
			if private {
				label, valid = custom.Label, true
				if custom.CanonicalID != "" && custom.CanonicalID != value {
					row.FilterPairs = append(row.FilterPairs, HGSpecPair{AttributeID: a.ID, ValueID: custom.CanonicalID})
				}
			}
			if !valid || (i > 0 && dimensionValues[a.ID] == nil) {
				return nil, nil, ErrHGAttributeInvalid
			}
			if i == 0 {
				dimensionValues[a.ID] = make(map[string]string)
			}
			key := strings.ToLower(label)
			if hgTypedSaleMeasurement(a) {
				// 例如 1 TB 与 1000 GB 是同一值；同版本以第一次出现的有效写法回填。
				key, _ = hgSpecInputIdentity(a, value)
				if previous := dimensionValues[a.ID][key]; previous != "" {
					value, label, pair.ValueID = previous, previous, previous
				}
			} else if previous := dimensionValues[a.ID][key]; previous != "" && previous != value &&
				!(strings.HasPrefix(previous, hgCustomSpecPrefix) && strings.HasPrefix(value, hgCustomSpecPrefix) && strings.EqualFold(previous, value)) {
				return nil, nil, ErrHGAttributeInvalid
			}
			dimensionValues[a.ID][key] = value
			if len(dimensionValues[a.ID]) > a.hgValueLimit() {
				return nil, nil, ErrHGAttributeInvalid
			}
			row.Pairs = append(row.Pairs, pair)
			row.Specs[a.Name] = label
		}
		hash, err := hgDraftSpecHash(row.Pairs, definitions)
		if err != nil {
			return nil, nil, err
		}
		if seen[hash] {
			return nil, nil, hgerrors.New(hgerrors.HGMallSKUCombinationDuplicate)
		}
		seen[hash] = true
		row.Hash = hex.EncodeToString(hash[:])
		if len(row.FilterPairs) != 0 {
			row.FilterPairs = append(row.FilterPairs, row.Pairs...)
		}
		rows = append(rows, row)
	}
	for _, a := range dimensions {
		if count := len(dimensionValues[a.ID]); count > 0 && count < a.MinValues {
			return nil, nil, ErrHGAttributeRequired
		}
	}
	if len(dimensionValues) < t.MinSaleDimensions {
		return nil, nil, hgPublishIssue("skus", "skus", "启用的销售规格维度少于类目要求。", ErrHGAttributeRequired)
	}
	if t.RequireCompleteMatrix {
		// 矩阵前面已去重，同一维度每款只允许一个值；比较笛卡尔积大小即可校验完整性。
		count := 1
		for _, values := range dimensionValues {
			count *= len(values)
		}
		if count != len(rows) {
			return nil, nil, hgPublishIssue("skus", "skus", "本类目要求提交现有规格值的全部组合。", ErrHGAttributeInvalid)
		}
	}
	return display, rows, nil
}

type hgSKUIdentity struct {
	ID        string `json:"id"`        // 跨版本稳定 SKU ID。
	Code      string `json:"code"`      // 单商品唯一的库存编码。
	Hash      string `json:"hash"`      // 旧选值 SHA-256 十六进制值。
	MatchHash string `json:"matchHash"` // 已绑定实例组合的 SHA-256 十六进制值；历史未回填时为空。
}

func hgWriteSKURevisions(ctx context.Context, tx *sql.Tx, id string, version uint64, revisions []hgSKURevision) error {
	keys := make([]hgSKUIdentity, len(revisions))
	for i, row := range revisions {
		keys[i] = hgSKUIdentity{Code: row.Code, Hash: row.Hash, MatchHash: row.MatchHash}
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, q.HGCommerceSKUIdentityLookupSQL, raw, id, id, id)
	if err != nil {
		return err
	}
	byHash := make(map[string]hgSKUIdentity, len(keys))
	byInstance := make(map[string]hgSKUIdentity, len(keys))
	byCode := make(map[string]bool, len(keys))
	for rows.Next() {
		var identity hgSKUIdentity
		var matchHash sql.NullString
		if err = rows.Scan(&identity.ID, &identity.Code, &identity.Hash, &matchHash); err != nil {
			break
		}
		identity.MatchHash = matchHash.String
		byHash[identity.Hash], byCode[identity.Code] = identity, true
		if matchHash.Valid {
			byInstance[matchHash.String] = identity
		}
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	newIdentities := make([]hgSKUIdentity, 0, len(revisions))
	var bindings []hgSKUIdentity
	for i := range revisions {
		row := &revisions[i]
		identity, legacy := byInstance[row.MatchHash], byHash[row.Hash]
		if identity.ID == "" {
			identity = legacy
		} else if legacy.ID != "" && identity.ID != legacy.ID {
			return ErrHGConflict
		}
		if identity.ID != "" {
			if row.Code != "" && row.Code != identity.Code {
				return ErrHGConflict
			}
			if identity.MatchHash == "" {
				bindings = append(bindings, hgSKUIdentity{ID: identity.ID, MatchHash: row.MatchHash})
			} else if identity.MatchHash != row.MatchHash {
				return ErrHGConflict
			}
			row.ID, row.Code = identity.ID, identity.Code
			continue
		}
		if row.Code == "" {
			row.Code = "SKU-" + row.Hash[:24]
		}
		if byCode[row.Code] {
			return ErrHGConflict
		}
		row.ID = util.GenerateBusinessID("CSKU")
		newIdentities = append(newIdentities, hgSKUIdentity{ID: row.ID, Code: row.Code, Hash: row.Hash, MatchHash: row.MatchHash})
		byCode[row.Code] = true
	}
	if err = hgBindSKUInstanceHashes(ctx, tx, id, bindings); err != nil {
		return err
	}
	if len(newIdentities) != 0 {
		raw, err = json.Marshal(newIdentities)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, q.HGCommerceSKUIdentityInsertSQL, id, raw); err != nil {
			return hgDBError(err)
		}
	}
	raw, err = json.Marshal(revisions)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, q.HGCommerceStructuredSKUsInsertSQL, id, version, raw)
	return hgDBError(err)
}

// hgDraftTemplate 区分继续编辑旧稿与接受当前规则；同一个基准版本也可能有不同的继承指纹。
func hgDraftTemplate(ctx context.Context, tx *sql.Tx, d HGDraftInput, pinnedFrom uint64, writing bool) (HGCategoryTemplate, bool, error) {
	if pinnedFrom != 0 {
		pinned, err := hgReadTemplate(ctx, tx, d.CategoryID, d.ProductType, d.TemplateVersion, false)
		if err != nil {
			return HGCategoryTemplate{}, false, err
		}
		if d.TemplateFingerprint == "" || d.TemplateFingerprint == pinned.TemplateFingerprint {
			current, err := hgReadEffectiveTemplate(ctx, tx, d.CategoryID, d.ProductType)
			if err != nil && !errors.Is(err, ErrHGTemplateInvalid) {
				return HGCategoryTemplate{}, false, err
			}
			return pinned, err != nil || !hgSameEffectiveTemplate(pinned, current), nil
		}
	}
	current, err := hgReadEffectiveTemplate(ctx, tx, d.CategoryID, d.ProductType)
	if err != nil {
		return HGCategoryTemplate{}, false, err
	}
	if current.Version != d.TemplateVersion || current.TemplateFingerprint != d.TemplateFingerprint {
		return HGCategoryTemplate{}, false, ErrHGTemplateChanged
	}
	if writing && current.TemplateFingerprint != "" {
		current.Version, err = hgFreezeEffectiveTemplate(ctx, tx, current)
	}
	return current, false, err
}

// hgWriteStructuredVersion 固定模板与参数后，再在同一事务中绑定授权图片和稳定 SKU。
func hgWriteStructuredVersion(ctx context.Context, tx *sql.Tx, user, merchant, id string, version uint64, d HGDraftInput, pinnedFrom uint64) error {
	template, keepOldSKUs, err := hgDraftTemplate(ctx, tx, d, pinnedFrom, true)
	if err != nil {
		return err
	}
	display, rows, err := hgBuildStructuredVersion(d, template)
	if err != nil {
		return err
	}
	specValues, err := hgResolveSKUInstances(id, template, d.CustomSpecs, d.Presentation, rows)
	if err != nil {
		return err
	}
	if keepOldSKUs {
		// 历史基础资料可继续维护；新增/删除规格组合需明确换用当前模板并重新提审。
		if err = hgEnsureSameSKUSet(ctx, tx, id, pinnedFrom, rows); err != nil {
			return err
		}
	}
	if d.ProductType == HGMembershipCard {
		if err = hgValidatePlans(ctx, tx, merchant, rows); err != nil {
			return err
		}
	}
	images, _ := json.Marshal(d.ImageURLs)
	attrs, _ := json.Marshal(d.Attributes)
	public, _ := json.Marshal(display)
	var extra any
	if d.CustomSpecs != nil {
		extra, _ = json.Marshal(d.CustomSpecs)
	}
	filterable := make(map[string]bool, len(template.Attributes))
	for _, a := range template.Attributes {
		if a.Kind != "sale" && a.Filterable && !a.Hidden && len(a.Options) > 0 {
			filterable[a.ID] = true
		}
	}
	var projected []HGSpecPair
	filterPairs := make(map[HGSpecPair]bool) // 多个私有值可以映射到同一公开筛选项。
	canonical := make(map[HGSpecPair]string) // 仅投影通过模板校验且参与筛选的标准值；不索引未映射的私有标识。
	if d.CustomSpecs != nil {
		for _, value := range d.CustomSpecs.Values {
			if filterable[value.AttributeID] {
				canonical[HGSpecPair{AttributeID: value.AttributeID, ValueID: value.ID}] = value.CanonicalID
			}
		}
	}
	for _, a := range d.Attributes {
		if filterable[a.AttributeID] {
			for _, value := range a.Values {
				if standard, custom := canonical[HGSpecPair{AttributeID: a.AttributeID, ValueID: value}]; custom {
					value = standard
				}
				if hgID(value) {
					pair := HGSpecPair{AttributeID: a.AttributeID, ValueID: value}
					if !filterPairs[pair] {
						projected = append(projected, pair)
						filterPairs[pair] = true
					}
				}
			}
		}
	}
	var filters any
	if len(projected) != 0 {
		filters, _ = json.Marshal(projected)
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceCreateStructuredVersionSQL, id, version, d.Title, d.Subtitle, d.Description, images, d.CategoryID, d.ProductType, template.Version, attrs, public, extra, filters); err != nil {
		return hgDBError(err)
	}
	if d.Presentation != nil {
		// 复制请求元数据，附加的服务端字段不回写调用方或改变同一请求的幂等摘要。
		presentation := *d.Presentation
		urls, err := hgValidatePresentation(d)
		if err != nil {
			return err
		}
		if err = hgWriteSKURevisions(ctx, tx, id, version, rows); err != nil {
			return err
		}
		if presentation.DefaultSKUID, err = hgValidatePresentationSpecs(&presentation, template, rows); err != nil {
			return err
		}
		if err = hgWriteProductPresentation(ctx, tx, user, id, version, urls, &presentation); err != nil {
			return err
		}
	} else {
		if err = hgBindVersionMedia(ctx, tx, user, id, d.ImageURLs); err != nil {
			return err
		}
		if err = hgWriteSKURevisions(ctx, tx, id, version, rows); err != nil {
			return err
		}
	}
	return hgWriteSKUInstanceSnapshots(ctx, tx, id, version, specValues, rows)
}

func hgEnsureSameSKUSet(ctx context.Context, tx *sql.Tx, product string, previous uint64, revisions []hgSKURevision) error {
	hashes := make(map[string]bool, len(revisions))
	for _, row := range revisions {
		hashes[row.Hash] = true
	}
	rows, err := tx.QueryContext(ctx, q.HGCommerceVersionSpecHashesSQL, product, previous)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			return err
		}
		if !hashes[hash] {
			return ErrHGTemplateChanged
		}
		delete(hashes, hash)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(hashes) != 0 {
		return ErrHGTemplateChanged
	}
	return nil
}

func hgReadVersionTemplate(ctx context.Context, tx *sql.Tx, product string, version uint64, fallback string) (string, string, uint32, error) {
	var category, kind string
	var template uint32
	err := tx.QueryRowContext(ctx, q.HGCommerceVersionTemplateSQL, product, version).Scan(&category, &kind, &template)
	if category == "" {
		category = fallback
	}
	return category, kind, template, err
}

func hgDraftCategoryError(err error, structured bool) error {
	if structured && errors.Is(err, ErrHGInvalid) {
		return ErrHGCategoryNotAllowed
	}
	return err
}
