package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// hgWriteTemplateUsage 同事务维护当前两个版本槽；历史和继承快照无需重复索引。
func hgWriteTemplateUsage(ctx context.Context, tx *sql.Tx, tmpl HGCategoryTemplate) error {
	if _, err := tx.ExecContext(ctx, q.HGCommerceTemplateUsageDeleteSQL, tmpl.CategoryID, tmpl.ProductType, false); err != nil {
		return err
	}
	if tmpl.Published {
		if _, err := tx.ExecContext(ctx, q.HGCommerceTemplateUsageDeleteSQL, tmpl.CategoryID, tmpl.ProductType, true); err != nil {
			return err
		}
	}
	attributes := tmpl.Attributes
	if tmpl.Rules != nil {
		attributes = make([]HGAttributeDefinition, 0, len(tmpl.Rules.Bindings))
		for _, binding := range tmpl.Rules.Bindings {
			// 引用只需稳定 ID 和角色，不写入整个字段规则。
			attributes = append(attributes, HGAttributeDefinition{ID: binding.Rule.ID, Kind: binding.Rule.Kind})
		}
	}
	if len(attributes) == 0 {
		return nil
	}
	raw, err := json.Marshal(attributes)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, q.HGCommerceTemplateUsageSaveSQL, tmpl.CategoryID, tmpl.ProductType, tmpl.Published, raw)
	return err
}

// hgValidateInlineCapabilities 保留独立内联定义，但不允许用同一公共 ID 绕过已明确限制的能力。
func hgValidateInlineCapabilities(ctx context.Context, db hgAttributeQuerier, attributes []HGAttributeDefinition, writing bool) error {
	if len(attributes) == 0 {
		return nil
	}
	byID := make(map[string]HGAttributeDefinition, len(attributes))
	ids := make([]string, 0, len(attributes))
	for _, attribute := range attributes {
		byID[attribute.ID] = attribute
		ids = append(ids, attribute.ID)
	}
	slices.Sort(ids)
	raw, _ := json.Marshal(ids)
	query := q.HGCommerceTemplateInlineCapabilitiesSQL
	if writing {
		query = q.HGCommerceTemplateInlineCapabilitiesWriteSQL
	}
	rows, err := db.QueryContext(ctx, query, raw)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var sku, filter sql.NullBool
		var hasValuePolicy bool
		if err := rows.Scan(&id, &sku, &filter, &hasValuePolicy); err != nil {
			return err
		}
		rule := byID[id]
		if hasValuePolicy && rule.AllowCustom {
			return hgTemplateIssue(id, "valuePolicy", "该属性已设置字典值策略，请转换为公共属性绑定后配置。")
		}
		if (rule.Kind == "sale" && sku.Valid && !sku.Bool) || ((rule.Filterable || rule.Searchable) && filter.Valid && !filter.Bool) {
			return ErrHGTemplateInvalid
		}
	}
	return rows.Err()
}
