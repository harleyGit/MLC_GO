package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// hgSpecValueRef 是 SKU 关联写入及买家组合键共用的规格实例引用。
type hgSpecValueRef struct {
	AttributeID string `json:"attributeId"` // 商品模板中稳定的销售维度。
	SpecValueID string `json:"specValueId"` // 对应商品实例，64 位小写十六进制。
}

type hgTypedSpecValue struct {
	Dimension string `json:"dimension"` // 冻结模板定义的计量量纲。
	BaseValue string `json:"baseValue"` // 该量纲基础单位的精确有理数，如容量以 B 为基础单位。
}

// hgSpecValueSnapshot 为一个内容版本批量写入商品规格实例，审核状态由商品版本决定。
type hgSpecValueSnapshot struct {
	hgSpecValueRef                    // 实例与所属销售维度。
	Input           string            `json:"valueId"`                    // 草稿协议原始值；展示和标准分类无需反向推算身份。
	StandardOption  string            `json:"standardOptionId,omitempty"` // 冻结的标准分类；未映射时为空。
	Source          string            `json:"source"`                     // standard、custom 或 typed。
	Label           string            `json:"label"`                      // 已校验的当前版本标签。
	NormalizedLabel string            `json:"normalizedLabel"`            // 同维度名称去重用的小写形式。
	Typed           *hgTypedSpecValue `json:"value,omitempty"`            // 非计量值为空。
	ImageURL        string            `json:"imageURL,omitempty"`         // 由同商品已绑定媒体解析为资产 ID；空为无规格图。
	Order           int               `json:"sortOrder"`                  // 本维度按当前 SKU 顺序第一次出现的位置，从 1 开始。
}

// hgSKUInstanceKey 与 Web 买家选规格的键一致。属性和实例 ID 已校验，不含分隔符。
func hgSKUInstanceKey(refs []hgSpecValueRef) string {
	if len(refs) == 0 {
		return "default"
	}
	// 调用方保留模板展示次序；组合身份统一按属性 ID 字典序。
	sorted := slices.Clone(refs)
	slices.SortFunc(sorted, func(a, b hgSpecValueRef) int { return strings.Compare(a.AttributeID, b.AttributeID) })
	var key strings.Builder
	for i, ref := range sorted {
		if i != 0 {
			key.WriteByte('|')
		}
		key.WriteString(ref.AttributeID)
		key.WriteByte(':')
		key.WriteString(ref.SpecValueID)
	}
	return key.String()
}

func hgSpecInstanceID(product, attribute, normalized string) string {
	digest := sha256.Sum256([]byte(product + "\x00" + attribute + "\x00" + normalized))
	return hex.EncodeToString(digest[:])
}

func hgTypedSaleMeasurement(a HGAttributeDefinition) bool {
	return a.Kind == "sale" && a.DataType == "measurement" && a.ValuePolicy != nil && a.ValuePolicy.Mode == hgTypedValue
}

// hgSpecInputIdentity 让标准别名沿用原实例，旧 custom: 值沿用历史大小写规则，计量值用精确基础单位。
func hgSpecInputIdentity(a HGAttributeDefinition, input string) (string, *hgTypedSpecValue) {
	if hgTypedSaleMeasurement(a) {
		if number, ok := hgConditionNumber(a, input); ok {
			typed := &hgTypedSpecValue{Dimension: a.UnitDimension, BaseValue: number.RatString()}
			return "measurement:" + typed.Dimension + ":" + typed.BaseValue, typed
		}
	}
	if strings.HasPrefix(input, hgCustomSpecPrefix) {
		return strings.ToLower(input), nil
	}
	return input, nil
}

// hgResolveSKUInstances 同时用于正常写入和历史回填，只以本版本冻结的模板、标签及图片为来源。
func hgResolveSKUInstances(product string, template HGCategoryTemplate, custom *HGCustomSpecConfig, presentation *HGProductPresentation, rows []hgSKURevision) ([]hgSpecValueSnapshot, error) {
	attributes, private, err := hgProductCustomSpecs(template, custom)
	if err != nil {
		return nil, err
	}
	definitions := make(map[string]HGAttributeDefinition, len(attributes))
	for _, a := range attributes {
		definitions[a.ID] = a
	}
	images := make(map[HGSpecPair]string)
	if presentation != nil {
		for _, image := range presentation.SpecImages {
			key, _ := hgSpecInputIdentity(definitions[image.AttributeID], image.ValueID)
			images[HGSpecPair{AttributeID: image.AttributeID, ValueID: key}] = image.ImageURL
		}
	}
	values := make(map[HGSpecPair]hgSpecValueRef)
	result := make([]hgSpecValueSnapshot, 0, hgMaxSaleDimensions*hgMaxTemplateValues)
	order := make(map[string]int, hgMaxSaleDimensions)
	for i := range rows {
		row := &rows[i]
		row.InstanceRefs = make([]hgSpecValueRef, 0, len(row.Pairs))
		for _, pair := range row.Pairs {
			a := definitions[pair.AttributeID]
			if a.Kind != "sale" {
				return nil, ErrHGTemplateChanged
			}
			input, typed := hgSpecInputIdentity(a, pair.ValueID)
			key := HGSpecPair{AttributeID: a.ID, ValueID: input}
			ref, found := values[key]
			if !found {
				ref = hgSpecValueRef{AttributeID: a.ID, SpecValueID: hgSpecInstanceID(product, a.ID, input)}
				order[a.ID]++
				value := hgSpecValueSnapshot{hgSpecValueRef: ref, Input: pair.ValueID, Label: row.Specs[a.Name],
					Source: "standard", ImageURL: images[key], Order: order[a.ID], Typed: typed}
				switch customValue, privateValue := private[pair]; {
				case privateValue:
					value.Source, value.StandardOption = "custom", customValue.CanonicalID
				case typed != nil:
					value.Source = "typed"
				case strings.HasPrefix(pair.ValueID, hgCustomSpecPrefix):
					value.Source = "custom"
				default:
					value.StandardOption = pair.ValueID
				}
				if value.Label == "" {
					return nil, ErrHGAttributeInvalid
				}
				value.NormalizedLabel = strings.ToLower(value.Label)
				result = append(result, value)
				values[key] = ref
			}
			row.InstanceRefs = append(row.InstanceRefs, ref)
		}
		hash := sha256.Sum256([]byte(hgSKUInstanceKey(row.InstanceRefs)))
		row.MatchHash = hex.EncodeToString(hash[:])
	}
	return result, nil
}

// hgWriteSKUInstanceSnapshots 只为存在实际组合的规格建关联，两次有界批量写与 SKU 版本一起提交。
func hgWriteSKUInstanceSnapshots(ctx context.Context, tx *sql.Tx, product string, version uint64, values []hgSpecValueSnapshot, rows []hgSKURevision) error {
	if len(values) == 0 {
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if err = hgCheckSpecWriteCount(ctx, tx, len(values), q.HGCommerceSpecValuesInsertSQL, raw, product, version); err != nil {
		return err
	}
	type hgSKULinks struct {
		ID     string           `json:"id"`     // 同一商品版本中已落库的 SKU ID。
		Values []hgSpecValueRef `json:"values"` // 每款至多五个已落库的实例，按模板次序排列。
	}
	links := make([]hgSKULinks, 0, len(rows))
	total := 0
	for _, row := range rows {
		links = append(links, hgSKULinks{ID: row.ID, Values: row.InstanceRefs})
		total += len(row.InstanceRefs)
	}
	raw, err = json.Marshal(links)
	if err != nil {
		return err
	}
	return hgCheckSpecWriteCount(ctx, tx, total, q.HGCommerceSKUSpecValuesInsertSQL, raw, version, product)
}

func hgBindSKUInstanceHashes(ctx context.Context, tx *sql.Tx, product string, bindings []hgSKUIdentity) error {
	if len(bindings) == 0 {
		return nil
	}
	raw, err := json.Marshal(bindings)
	if err != nil {
		return err
	}
	return hgCheckSpecWriteCount(ctx, tx, len(bindings), q.HGCommerceSKUIdentityBindSpecValuesSQL, raw, product)
}

func hgCheckSpecWriteCount(ctx context.Context, tx *sql.Tx, expected int, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return hgDBError(err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(expected) {
		return fmt.Errorf("商品规格写入不完整：预期 %d 条，实际 %d 条", expected, count)
	}
	return nil
}
