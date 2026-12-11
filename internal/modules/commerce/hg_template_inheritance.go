package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// hgMergePublishedTemplateLayer 只继承每层的本地定义，不把中间节点冻结的旧祖先字段当成覆盖。
// 若旧子规则与后来生效的强制合规项冲突，保留上级强制项，但不改写旧子模板。
func hgMergePublishedTemplateLayer(terms map[string]hgTemplateTerm, layer hgTemplateLayer) error {
	set := func(a HGAttributeDefinition) {
		if !terms[a.ID].attr.Forced {
			terms[a.ID] = hgTemplateTerm{attr: a}
		}
	}
	if layer.rules == nil {
		for _, a := range layer.attributes {
			set(a)
		}
		return nil
	}
	for _, id := range layer.rules.ExcludeIDs {
		if !terms[id].attr.Forced {
			delete(terms, id) // 旧排除项可指向已移除的属性；后来升为强制时不得继续排除。
		}
	}
	local := make(map[string]HGAttributeDefinition, len(layer.attributes))
	for _, a := range layer.attributes {
		local[a.ID] = a
	}
	for _, binding := range layer.rules.Bindings {
		a, ok := local[binding.Rule.ID]
		if !ok {
			return ErrHGTemplateInvalid
		}
		set(a)
	}
	return nil
}

// hgReadEffectiveTemplate 只读取实际祖先链和已发布源版本；不写库、不依赖 Redis 指针或可变字典。
func hgReadEffectiveTemplate(ctx context.Context, db hgAttributeQuerier, category, kind string) (HGCategoryTemplate, error) {
	layers, err := hgReadTemplateLayers(ctx, db, category, kind, true)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	return hgResolveEffectiveTemplate(ctx, db, category, kind, layers)
}

// hgResolveEffectiveTemplate 在当前读取快照计算商家表单；运维也用它比较同一份已发布结果。
func hgResolveEffectiveTemplate(ctx context.Context, db hgAttributeQuerier, category, kind string, layers []hgTemplateLayer) (HGCategoryTemplate, error) {
	base := HGCategoryTemplate{CategoryID: category, ProductType: kind, Published: true, Attributes: []HGAttributeDefinition{}}
	var rules *HGCategoryRules
	if len(layers) != 0 && layers[len(layers)-1].category == category {
		local := layers[len(layers)-1]
		base.Version = local.version
		base.Attributes = local.attributes
		rules = local.rules
		base.hgApplyTemplateConfig(local.rules)
		if local.rules != nil {
			hgSortCompiledAttributes(base.Attributes)
		}
	} else {
		// 实物可从上级继承；会员仍要求叶子显式发布同类型模板，且不打开会员专属类目的实物准入。
		if kind != HGPhysical {
			return HGCategoryTemplate{}, ErrHGTemplateInvalid
		}
		var membershipOnly bool
		if err := db.QueryRowContext(ctx, q.HGCommerceTemplateOtherTypeSQL, category).Scan(&membershipOnly); err != nil {
			return HGCategoryTemplate{}, err
		}
		if membershipOnly {
			return HGCategoryTemplate{}, ErrHGTemplateInvalid
		}
		base.Version = hgDefaultTemplate
	}
	if len(layers) == 0 || (len(layers) == 1 && layers[0].category == category && layers[0].rules == nil) {
		return base, nil
	}

	attrs, err := hgEffectiveTemplateAttributes(layers)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	raw, err := json.Marshal(attrs)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	if len(attrs) == len(base.Attributes) {
		local := append([]HGAttributeDefinition{}, base.Attributes...)
		hgSortCompiledAttributes(local)
		previous, err := json.Marshal(local)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		if bytes.Equal(raw, previous) {
			return base, nil // 内容相同则沿用原快照，兼容尚未发送指纹的客户端。
		}
	}
	// 校验组合后的上限、角色与条件引用；规则冲突时拒绝新稿，不以空模板绕过。
	if !hgValidTemplateAttributes(attrs) || !hgTemplatePolicyFits(attrs, rules) {
		return HGCategoryTemplate{}, ErrHGTemplateInvalid
	}
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "v1\x00%s\x00%s\x00%t\x00", category, kind, base.AllowCustomDimension)
	if base.MaxSaleDimensions != 0 || base.MaxSKUCount != 0 {
		// 不改变无覆写类目的历史指纹。
		_, _ = fmt.Fprintf(hash, "%d\x00%d\x00", base.MaxSaleDimensions, base.MaxSKUCount)
	}
	if base.MinSaleDimensions != 0 || base.DisableSaleDimensions || base.RequireCompleteMatrix {
		_, _ = fmt.Fprintf(hash, "sku-policy\x00%d\x00%t\x00%t\x00", base.MinSaleDimensions, base.DisableSaleDimensions, base.RequireCompleteMatrix)
	}
	_, _ = hash.Write(raw)
	base.TemplateFingerprint = hex.EncodeToString(hash.Sum(nil))
	base.Attributes = attrs
	return base, nil
}

// hgEffectiveTemplateAttributes 保留上级冻结选项，不读取当前可变字典。
func hgEffectiveTemplateAttributes(layers []hgTemplateLayer) ([]HGAttributeDefinition, error) {
	terms := make(map[string]hgTemplateTerm, hgMaxTemplateAttrs)
	for _, layer := range layers {
		if err := hgMergePublishedTemplateLayer(terms, layer); err != nil {
			return nil, err
		}
	}
	attrs := make([]HGAttributeDefinition, 0, len(terms))
	for _, term := range terms {
		attrs = append(attrs, term.attr)
	}
	hgSortCompiledAttributes(attrs)
	return attrs, nil
}

func hgValidTemplateFingerprint(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	for i := range len(value) {
		ch := value[i]
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

// hgNextCategoryTemplateVersion 在已持有类目行锁的事务中递增，不覆盖人工草稿或历史合成快照。
func hgNextCategoryTemplateVersion(ctx context.Context, tx *sql.Tx, category, kind string, floor uint32) (uint32, error) {
	var highest uint32
	if err := tx.QueryRowContext(ctx, q.HGCommerceTemplateMaxVersionSQL, category, kind).Scan(&highest); err != nil {
		return 0, err
	}
	highest = max(highest, floor)
	if highest == math.MaxUint32 {
		return 0, ErrHGTemplateChanged
	}
	return highest + 1, nil
}

// hgFreezeEffectiveTemplate 只在商品写事务内为已校验的合成规则登记可供历史回读的版本。
func hgFreezeEffectiveTemplate(ctx context.Context, tx *sql.Tx, t HGCategoryTemplate) (uint32, error) {
	hash, err := hex.DecodeString(t.TemplateFingerprint)
	if err != nil || len(hash) != sha256.Size {
		return 0, ErrHGTemplateInvalid
	}
	var version uint32
	err = tx.QueryRowContext(ctx, q.HGCommerceEffectiveTemplateVersionSQL, t.CategoryID, t.ProductType, hash).Scan(&version)
	if !errors.Is(err, sql.ErrNoRows) {
		return version, err
	}
	version, err = hgNextCategoryTemplateVersion(ctx, tx, t.CategoryID, t.ProductType, t.Version)
	if err != nil {
		return 0, err
	}
	attributes, err := json.Marshal(t.Attributes)
	if err != nil {
		return 0, err
	}
	var rules any
	if t.AllowCustomDimension || t.MaxSaleDimensions != 0 || t.MaxSKUCount != 0 ||
		t.MinSaleDimensions != 0 || t.DisableSaleDimensions || t.RequireCompleteMatrix {
		// 合成快照不参与继承或运维编辑；仅保留历史表单需要的本类目选项。
		rules, _ = json.Marshal(HGCategoryRules{AllowCustomDimension: t.AllowCustomDimension, MaxSaleDimensions: t.MaxSaleDimensions, MaxSKUCount: t.MaxSKUCount,
			MinSaleDimensions: t.MinSaleDimensions, DisableSaleDimensions: t.DisableSaleDimensions, RequireCompleteMatrix: t.RequireCompleteMatrix})
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceEffectiveTemplateSaveSQL, t.CategoryID, t.ProductType, version, attributes, rules, hash); err != nil {
		return 0, err
	}
	return version, nil
}

func hgSameEffectiveTemplate(a, b HGCategoryTemplate) bool {
	if a.TemplateFingerprint != "" || b.TemplateFingerprint != "" {
		return a.TemplateFingerprint == b.TemplateFingerprint
	}
	return a.Version == b.Version
}
