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
	"slices"
	"strings"
)

const hgMaxSKUs = 500 // 单商品结构化 SKU 上限；旧协议仍限制为 200。

// HGSpecPair 是 SKU 规格哈希及商品选择协议；标准值 ID 不随展示名称变化。
type HGSpecPair struct {
	AttributeID string `json:"attributeId"` // 对应模板的销售属性 ID。
	ValueID     string `json:"valueId"`     // 标准选项 ID；custom: 开头为商家自定义标签。
}

// HGGenerateSpecHash 只对规范化 ID 排序计算哈希，不依赖展示名或输入顺序。
func HGGenerateSpecHash(specs []HGSpecPair) ([32]byte, error) {
	normalized := make([]HGSpecPair, len(specs))
	copy(normalized, specs)
	slices.SortFunc(normalized, func(a, b HGSpecPair) int { return strings.Compare(a.AttributeID, b.AttributeID) })
	for i := range normalized {
		p := &normalized[i]
		if !hgID(p.AttributeID) || len(p.AttributeID) > 32 || (i > 0 && normalized[i-1].AttributeID == p.AttributeID) {
			return [32]byte{}, ErrHGAttributeInvalid
		}
		if label, custom := strings.CutPrefix(p.ValueID, hgCustomSpecPrefix); custom {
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
		return ErrHGTemplateInvalid
	}
	if !hgText(d.Title, 120, true) || !hgText(d.Subtitle, 200, false) || !hgLongText(d.Description, 4096) ||
		len(d.ImageURLs) < 1 || len(d.ImageURLs) > 5 || len(d.SKUs) == 0 || editing != (d.ExpectedVersion != 0) {
		return ErrHGInvalid
	}
	if len(d.SKUs) > hgMaxSKUs {
		return hgerrors.New(hgerrors.HGMallSKULimitExceeded)
	}
	if len(d.Attributes) > hgMaxTemplateAttrs {
		return ErrHGAttributeInvalid
	}
	images := make(map[string]bool, len(d.ImageURLs))
	for _, url := range d.ImageURLs {
		if url == "" || len(url) > 1024 || images[url] {
			return ErrHGInvalid
		}
		images[url] = true
	}
	for _, sku := range d.SKUs {
		if len(sku.SpecPairs) > hgMaxSaleDimensions {
			return hgerrors.New(hgerrors.HGMallSKULimitExceeded)
		}
		if (sku.SKUCode != "" && !hgID(sku.SKUCode)) || len(sku.Specs) != 0 ||
			sku.PriceCent < 1 || sku.PriceCent > 1000000000 ||
			(sku.GroupPriceCent != nil && (*sku.GroupPriceCent < 1 || *sku.GroupPriceCent > sku.PriceCent)) ||
			sku.InitialStock < 0 || sku.InitialStock > 100000 || (sku.ImageURL != "" && !images[sku.ImageURL]) {
			return ErrHGInvalid
		}
		if d.ProductType == HGMembershipCard {
			if !hgID(sku.MembershipPlanID) || sku.GroupPriceCent != nil || sku.MembershipPlanVersion == 0 {
				return hgMembershipError()
			}
		} else if sku.MembershipPlanID != "" || sku.MembershipPlanVersion != 0 {
			return ErrHGTemplateInvalid
		}
	}
	return nil
}

// hgSKURevision 是批量 JSON_TABLE 写入的内部协议；哈希和显示规格只能由服务端生成。
type hgSKURevision struct {
	ID          string            `json:"id"`          // 跨版本稳定 SKU ID，老库存按 Code 对应。
	Code        string            `json:"code"`        // 商家编码，不能为另一组合复用。
	Hash        string            `json:"hash"`        // SHA-256 十六进制字符串。
	Specs       map[string]string `json:"specs"`       // 由模板转换出的展示规格。
	Pairs       []HGSpecPair      `json:"pairs"`       // 规格 ID 及当前版本展示顺序。
	Price       int64             `json:"price"`       // 单买价，人民币分。
	GroupPrice  *int64            `json:"groupPrice"`  // 拼单价，人民币分；nil 为未配置。
	Stock       int64             `json:"stock"`       // 初始库存，已存在的权威库存保持不变。
	Image       string            `json:"image"`       // 授权后的 SKU 图片 URL；空为无专属图。
	Plan        string            `json:"plan"`        // 已选择的会员权益方案；实物为空。
	PlanVersion uint32            `json:"planVersion"` // 固定权益版本；实物为 0。
}

// hgBuildStructuredVersion 校验必填、可选值与规格矩阵；允许只保存实际销售的组合。
func hgBuildStructuredVersion(d HGDraftInput, t HGCategoryTemplate) ([]HGAttributeDisplay, []hgSKURevision, error) {
	definitions := make(map[string]HGAttributeDefinition, len(t.Attributes))
	for _, a := range t.Attributes {
		definitions[a.ID] = a
	}
	attributes := make(map[string][]string, len(d.Attributes))
	for _, attr := range d.Attributes {
		a, ok := definitions[attr.AttributeID]
		if !ok || a.Kind == "sale" || attributes[attr.AttributeID] != nil || len(attr.Values) < 1 || len(attr.Values) > a.hgValueLimit() {
			return nil, nil, ErrHGAttributeInvalid
		}
		labels := make([]string, 0, len(attr.Values))
		for _, value := range attr.Values {
			label, valid := a.hgLabel(value)
			if !valid || slices.ContainsFunc(labels, func(existing string) bool { return strings.EqualFold(existing, label) }) {
				return nil, nil, ErrHGAttributeInvalid
			}
			labels = append(labels, label)
		}
		attributes[a.ID] = labels
	}
	display := make([]HGAttributeDisplay, 0, len(attributes))
	dimensions := make([]HGAttributeDefinition, 0, hgMaxSaleDimensions)
	for _, a := range t.Attributes {
		if a.Kind == "sale" {
			dimensions = append(dimensions, a)
		} else if labels := attributes[a.ID]; len(labels) != 0 {
			display = append(display, HGAttributeDisplay{Name: a.Name, Values: labels, Unit: a.Unit})
		} else if a.Required {
			return nil, nil, ErrHGAttributeRequired
		}
	}
	rows := make([]hgSKURevision, 0, len(d.SKUs))
	seen := make(map[[32]byte]bool, len(d.SKUs))
	dimensionValues := make(map[string]map[string]bool, len(dimensions))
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
				return nil, nil, ErrHGAttributeRequired
			}
			if value == "" {
				if i > 0 && dimensionValues[a.ID] != nil {
					return nil, nil, ErrHGAttributeInvalid
				}
				continue
			}
			label, valid := a.hgLabel(value)
			if !valid || (i > 0 && dimensionValues[a.ID] == nil) {
				return nil, nil, ErrHGAttributeInvalid
			}
			if i == 0 {
				dimensionValues[a.ID] = make(map[string]bool)
			}
			dimensionValues[a.ID][strings.ToLower(label)] = true
			if len(dimensionValues[a.ID]) > a.hgValueLimit() {
				return nil, nil, ErrHGAttributeInvalid
			}
			row.Pairs = append(row.Pairs, HGSpecPair{AttributeID: a.ID, ValueID: value})
			row.Specs[a.Name] = label
		}
		hash, err := HGGenerateSpecHash(row.Pairs)
		if err != nil {
			return nil, nil, err
		}
		if seen[hash] {
			return nil, nil, hgerrors.New(hgerrors.HGMallSKUCombinationDuplicate)
		}
		seen[hash] = true
		row.Hash = hex.EncodeToString(hash[:])
		rows = append(rows, row)
	}
	return display, rows, nil
}

type hgSKUIdentity struct {
	ID   string `json:"id"`   // 跨版本稳定 SKU ID。
	Code string `json:"code"` // 单商品唯一的库存编码。
	Hash string `json:"hash"` // 规格 SHA-256 十六进制值。
}

func hgWriteSKURevisions(ctx context.Context, tx *sql.Tx, id string, version uint64, revisions []hgSKURevision) error {
	keys := make([]hgSKUIdentity, len(revisions))
	for i, row := range revisions {
		keys[i] = hgSKUIdentity{Code: row.Code, Hash: row.Hash}
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, q.HGCommerceSKUIdentityLookupSQL, raw, id, raw, id)
	if err != nil {
		return err
	}
	byHash, byCode := make(map[string]hgSKUIdentity, len(keys)), make(map[string]string, len(keys))
	for rows.Next() {
		var identity hgSKUIdentity
		if err = rows.Scan(&identity.ID, &identity.Code, &identity.Hash); err != nil {
			break
		}
		identity.Hash = strings.ToLower(identity.Hash)
		byHash[identity.Hash], byCode[identity.Code] = identity, identity.Hash
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	newIdentities := make([]hgSKUIdentity, 0, len(revisions))
	for i := range revisions {
		row := &revisions[i]
		if identity, found := byHash[row.Hash]; found {
			if row.Code != "" && row.Code != identity.Code {
				return ErrHGConflict
			}
			row.ID, row.Code = identity.ID, identity.Code
			continue
		}
		if row.Code == "" {
			row.Code = "SKU-" + row.Hash[:24]
		}
		if byCode[row.Code] != "" {
			return ErrHGConflict
		}
		row.ID = util.GenerateBusinessID("CSKU")
		newIdentities = append(newIdentities, hgSKUIdentity{ID: row.ID, Code: row.Code, Hash: row.Hash})
		byCode[row.Code] = row.Hash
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

// hgWriteStructuredVersion 固定模板与参数后，再在同一事务中绑定授权图片和稳定 SKU。
func hgWriteStructuredVersion(ctx context.Context, tx *sql.Tx, user, merchant, id string, version uint64, d HGDraftInput, pinned bool) error {
	var requested uint32
	if pinned {
		requested = d.TemplateVersion
	}
	template, err := hgReadTemplate(ctx, tx, d.CategoryID, d.ProductType, requested, false)
	if err != nil {
		return err
	}
	if template.Version != d.TemplateVersion {
		return ErrHGTemplateChanged
	}
	display, rows, err := hgBuildStructuredVersion(d, template)
	if err != nil {
		return err
	}
	if d.ProductType == HGMembershipCard {
		if err = hgValidatePlans(ctx, tx, merchant, rows); err != nil {
			return err
		}
	}
	images, _ := json.Marshal(d.ImageURLs)
	attrs, _ := json.Marshal(d.Attributes)
	public, _ := json.Marshal(display)
	if _, err = tx.ExecContext(ctx, q.HGCommerceCreateStructuredVersionSQL, id, version, d.Title, d.Subtitle, d.Description, images, d.CategoryID, d.ProductType, d.TemplateVersion, attrs, public); err != nil {
		return hgDBError(err)
	}
	if err = hgBindVersionMedia(ctx, tx, user, id, d.ImageURLs); err != nil {
		return err
	}
	return hgWriteSKURevisions(ctx, tx, id, version, rows)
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
