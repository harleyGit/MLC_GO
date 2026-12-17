package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// HGSKUSelectionValue 是消费者选择器中的稳定选项；标签不会用于成交匹配。
type HGSKUSelectionValue struct {
	ID               string `json:"id"`                         // 在其所属维度内唯一的规格值 ID。
	Label            string `json:"label"`                      // 已审商品版本的实际展示名。
	Hex              string `json:"hex,omitempty"`              // 已审核快照的标准色块；空使用文字样式。
	ImageURL         string `json:"imageURL,omitempty"`         // 版本中该规格值实际绑定的展示图，可缺省。
	StandardOptionID string `json:"standardOptionId,omitempty"` // 自定义值的标准分类，不参与选择身份和报价。
	StandardLabel    string `json:"standardLabel,omitempty"`    // 发布快照中的标准分类名称；未映射时为空。
}

// HGSKUSelectionDimension 表示可选择的一组销售规格。
type HGSKUSelectionDimension struct {
	ID     string                `json:"attributeId"`               // 模板稳定属性 ID；旧商品使用其历史属性名称。
	Name   string                `json:"name"`                      // 已审快照名称。
	Style  string                `json:"skuDisplayStyle,omitempty"` // 配置为色块或图片时增强选择器，历史商品仍为文字。
	Values []HGSKUSelectionValue `json:"values"`                    // 矩阵实际存在的候选值。
}

// HGSKUSelectionItem 是公开 SKU 快照，仅表达展示可售，不是库存承诺。
type HGSKUSelectionItem struct {
	ID             string            `json:"skuId"`                    // 购买时需重新校验的稳定 SKU ID。
	Values         map[string]string `json:"values"`                   // 按属性 ID 记录此 SKU 的选择值；默认 SKU 为空映射。
	PriceCent      int64             `json:"priceCent"`                // 当前单买价，人民币分。
	GroupPriceCent *int64            `json:"groupPriceCent,omitempty"` // 可选拼单展示价，人民币分。
	ImageURL       string            `json:"imageURL,omitempty"`       // 规格专图，空表示商品主图。
	Available      bool              `json:"available"`                // 有可售库存且未被停用。
	Disabled       bool              `json:"disabled"`                 // 停用区别于无库存。
}

// HGSKUOptions 将规格、线上版本与实时库存状态一次返回，供列表懒加载及详情恢复。
type HGSKUOptions struct {
	ProductID        string                         `json:"productId"`            // 商品业务 ID。
	ProductVersion   uint64                         `json:"productVersion"`       // 报价及内容变化后的商品写版本。
	PublishedVersion uint64                         `json:"publishedVersion"`     // 正在展示的已审内容版本。
	DefaultSKUID     string                         `json:"defaultSkuId"`         // 优先选择有货的低价 SKU；全缺货时仍可查看。
	Dimensions       []HGSKUSelectionDimension      `json:"dimensions"`           // 最多五个规格维度。
	SKUs             []HGSKUSelectionItem           `json:"skus"`                 // 最多 500 款；未公开的版本不返回。
	ImageMedia       map[string]HGCommerceImageInfo `json:"imageMedia,omitempty"` // 矩阵中实际使用的规格图片；按 URL 去重，只返回授权衍生图。
}

func hgPublicMissing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return hgerrors.Wrap(hgerrors.HGMallProductNotFound, err)
	}
	return err
}

// HGSummary 为详情首屏查询已上架版本，不加载 SKU 矩阵。
func (s *HGService) HGSummary(ctx context.Context, user, product string) (HGProduct, error) {
	if user == "" || !hgID(product) {
		return HGProduct{}, ErrHGInvalid
	}
	if cached, found, err := s.hgCachedSummary(ctx, product); err != nil || found {
		return cached, err
	}
	p := HGProduct{Currency: "CNY", SaleStatus: "ON_SHELF", AuditStatus: "APPROVED"}
	var images, attributes, presentation []byte
	err := s.repo.db.QueryRowContext(ctx, q.HGCommerceOneSummarySQL, product).Scan(&p.ProductID, &p.MerchantID, &p.CategoryID, &p.PublishedVersion, &p.Version,
		&p.Title, &p.Subtitle, &p.Description, &images, &p.ProductType, &p.TemplateVersion, &attributes, &p.ShopName,
		&p.MinPriceCent, &p.MaxPriceCent, &p.MinGroupPrice, &p.SKUCount, &presentation, &p.CategoryName)
	if err != nil {
		return HGProduct{}, hgPublicMissing(err)
	}
	if err = json.Unmarshal(images, &p.ImageURLs); err != nil {
		return HGProduct{}, err
	}
	if len(presentation) != 0 {
		if err = json.Unmarshal(presentation, &p.Presentation); err != nil {
			return HGProduct{}, err
		}
		if p.Presentation != nil {
			// 首屏只携带轮播和规格值图；其余长图数据随装修内容按需读取。
			keep := make(map[string]bool, len(p.ImageURLs)+len(p.Presentation.SpecImages))
			for _, url := range p.ImageURLs {
				keep[url] = true
			}
			for _, image := range p.Presentation.SpecImages {
				keep[image.ImageURL] = true
			}
			for url := range p.Presentation.Media {
				if !keep[url] {
					delete(p.Presentation.Media, url)
				}
			}
		}
	}
	if len(attributes) != 0 {
		if err = json.Unmarshal(attributes, &p.AttributeDisplay); err != nil {
			return HGProduct{}, err
		}
		p.AttributeDisplay = slices.DeleteFunc(p.AttributeDisplay, func(a HGAttributeDisplay) bool { return a.Hidden })
	}
	p.DraftVersion = p.PublishedVersion
	s.hgRememberSummary(ctx, p)
	return p, nil
}

// HGPublicSKUOptions 获取发布指针、模板与 SKU 的一致读取快照。价格/库存不经 Redis 或客户端确认成交。
func (s *HGService) HGPublicSKUOptions(ctx context.Context, user, product string) (HGSKUOptions, error) {
	if user == "" || !hgID(product) {
		return HGSKUOptions{}, ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return HGSKUOptions{}, err
	}
	defer tx.Rollback()
	p, err := hgProductState(tx.QueryRowContext(ctx, q.HGCommercePublicOneSQL, product))
	if err != nil {
		return HGSKUOptions{}, hgPublicMissing(err)
	}
	category, kind, version, err := hgReadVersionTemplate(ctx, tx, product, p.PublishedVersion, p.CategoryID)
	if err != nil {
		return HGSKUOptions{}, err
	}
	var template HGCategoryTemplate
	var preferred string
	specImages := map[HGSpecPair]string{}
	var privateValues map[HGSpecPair]HGCustomSpecValue // 同一已发布版本中的实例，不读取商家草稿。
	var imageMeta map[string]HGCommerceImageInfo
	if version != 0 {
		template, err = hgReadTemplate(ctx, tx, category, kind, version, false)
		if err != nil {
			return HGSKUOptions{}, err
		}
		if template.AllowCustomDimension || slices.ContainsFunc(template.Attributes, func(a HGAttributeDefinition) bool {
			return a.Kind == "sale" && a.hgCanCreateSpecValue()
		}) {
			var raw []byte
			if err = tx.QueryRowContext(ctx, q.HGCommerceVersionCustomSpecsSQL, product, p.PublishedVersion).Scan(&raw); err != nil {
				return HGSKUOptions{}, err
			}
			var custom *HGCustomSpecConfig
			if len(raw) != 0 {
				if err = json.Unmarshal(raw, &custom); err != nil {
					return HGSKUOptions{}, err
				}
			}
			template.Attributes, privateValues, err = hgProductCustomSpecs(template, custom)
			if err != nil {
				return HGSKUOptions{}, err
			}
		}
		var defaultRaw, imagesRaw, metaRaw []byte
		if err = tx.QueryRowContext(ctx, q.HGCommercePresentationSelectionSQL, product, p.PublishedVersion).
			Scan(&defaultRaw, &imagesRaw, &metaRaw); err != nil {
			return HGSKUOptions{}, err
		}
		if len(defaultRaw) != 0 {
			if err = json.Unmarshal(defaultRaw, &preferred); err != nil {
				return HGSKUOptions{}, err
			}
		}
		if len(imagesRaw) != 0 {
			var images []HGProductSpecImage
			if err = json.Unmarshal(imagesRaw, &images); err != nil {
				return HGSKUOptions{}, err
			}
			for _, image := range images {
				specImages[image.HGSpecPair] = image.ImageURL
			}
		}
		if len(metaRaw) != 0 {
			if err = json.Unmarshal(metaRaw, &imageMeta); err != nil {
				return HGSKUOptions{}, err
			}
		}
	}
	result := HGSKUOptions{ProductID: product, ProductVersion: p.Version, PublishedVersion: p.PublishedVersion,
		Dimensions: []HGSKUSelectionDimension{}, SKUs: make([]HGSKUSelectionItem, 0, 12)}
	if len(imageMeta) != 0 {
		result.ImageMedia = make(map[string]HGCommerceImageInfo)
	}
	byID := make(map[string]int, hgMaxSaleDimensions)
	standardOptions := make(map[HGSpecPair]HGAttributeOption)
	selectedValues := make(map[string]map[string]bool, hgMaxSaleDimensions)
	for _, a := range template.Attributes {
		if a.Kind == "sale" {
			byID[a.ID] = len(result.Dimensions)
			result.Dimensions = append(result.Dimensions, HGSKUSelectionDimension{ID: a.ID, Name: a.Name, Style: a.SKUStyle})
			for _, option := range a.Options {
				standardOptions[HGSpecPair{AttributeID: a.ID, ValueID: option.ID}] = option
			}
		}
	}
	hgAdd := func(item *HGSKUSelectionItem, attr, value, name, label string, pair HGSpecPair) {
		index, found := byID[attr]
		if !found {
			index = len(result.Dimensions)
			byID[attr] = index
			result.Dimensions = append(result.Dimensions, HGSKUSelectionDimension{ID: attr, Name: name})
		}
		if selectedValues[attr] == nil {
			selectedValues[attr] = make(map[string]bool)
		}
		if !selectedValues[attr][value] {
			selectedValues[attr][value] = true
			dimension := &result.Dimensions[index]
			option := HGSKUSelectionValue{ID: value, Label: label}
			standard := standardOptions[pair]
			if custom := privateValues[pair]; custom.CanonicalID != "" {
				standard = standardOptions[HGSpecPair{AttributeID: attr, ValueID: custom.CanonicalID}]
				option.StandardOptionID, option.StandardLabel = standard.ID, standard.Label
			}
			if dimension.Style == "color_swatch" {
				option.Hex = standard.Hex
			}
			if dimension.Style == "image" {
				option.ImageURL = specImages[pair]
				if meta, ok := imageMeta[option.ImageURL]; ok {
					result.ImageMedia[option.ImageURL] = meta
				}
			}
			dimension.Values = append(dimension.Values, option)
		}
		item.Values[attr] = value
	}
	rows, err := tx.QueryContext(ctx, q.HGCommerceSKUOptionsSQL, product, p.PublishedVersion)
	if err != nil {
		return HGSKUOptions{}, err
	}
	defer rows.Close()
	best := -1
	for rows.Next() {
		if len(result.SKUs) >= hgMaxSKUs {
			return HGSKUOptions{}, ErrHGConflict
		}
		var item HGSKUSelectionItem
		var labelsRaw, pairsRaw []byte
		if err = rows.Scan(&item.ID, &labelsRaw, &pairsRaw, &item.PriceCent, &item.GroupPriceCent, &item.ImageURL, &item.Available, &item.Disabled); err != nil {
			return HGSKUOptions{}, err
		}
		item.Available = item.Available && !item.Disabled
		item.Values = make(map[string]string, hgMaxSaleDimensions)
		var labels map[string]string
		if err = json.Unmarshal(labelsRaw, &labels); err != nil {
			return HGSKUOptions{}, err
		}
		if len(pairsRaw) != 0 {
			var pairs []HGSpecPair
			if err = json.Unmarshal(pairsRaw, &pairs); err != nil {
				return HGSKUOptions{}, err
			}
			for _, pair := range pairs {
				dimension, found := byID[pair.AttributeID]
				if !found {
					return HGSKUOptions{}, ErrHGTemplateChanged
				}
				name := result.Dimensions[dimension].Name
				value := pair.ValueID
				if strings.HasPrefix(value, hgCustomSpecPrefix) {
					value = strings.ToLower(value)
				}
				hgAdd(&item, pair.AttributeID, value, name, labels[name], pair)
				if item.ImageURL == "" {
					item.ImageURL = specImages[pair]
				}
			}
		} else {
			names := make([]string, 0, len(labels))
			for name := range labels {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				hgAdd(&item, name, labels[name], name, labels[name], HGSpecPair{})
			}
		}
		if best < 0 || (item.Available && !result.SKUs[best].Available) ||
			(item.Available == result.SKUs[best].Available && ((!item.Disabled && result.SKUs[best].Disabled) ||
				(item.Disabled == result.SKUs[best].Disabled && item.PriceCent < result.SKUs[best].PriceCent))) {
			best = len(result.SKUs)
		}
		if meta, ok := imageMeta[item.ImageURL]; ok {
			result.ImageMedia[item.ImageURL] = meta
		}
		result.SKUs = append(result.SKUs, item)
	}
	if err = rows.Err(); err != nil {
		return HGSKUOptions{}, err
	}
	if best >= 0 {
		result.DefaultSKUID = result.SKUs[best].ID
	}
	if preferred != "" {
		i := slices.IndexFunc(result.SKUs, func(item HGSKUSelectionItem) bool { return item.ID == preferred && item.Available && !item.Disabled })
		if i >= 0 {
			result.DefaultSKUID = result.SKUs[i].ID
		}
	}
	result.Dimensions = slices.DeleteFunc(result.Dimensions, func(d HGSKUSelectionDimension) bool { return len(d.Values) == 0 })
	if err = tx.Commit(); err != nil {
		return HGSKUOptions{}, err
	}
	return result, nil
}

// HGPublishedPresentation 只读取仍为线上有效版本的装修内容，不暴露审核草稿。
func (s *HGService) HGPublishedPresentation(ctx context.Context, user, product string, version uint64) (*HGProductPresentation, error) {
	if user == "" || !hgID(product) || version == 0 {
		return nil, ErrHGInvalid
	}
	p, err := hgReadProductPresentation(s.repo.db.QueryRowContext(ctx, q.HGCommercePublicPresentationSQL, product, version))
	return hgPublicPresentation(p), hgPublicMissing(err)
}

// HGShopRecommendations 返回当前公开商品同店最近上架的最多四件商品，不透出商家草稿。
func (s *HGService) HGShopRecommendations(ctx context.Context, user, product string) (HGPage, error) {
	if user == "" || !hgID(product) {
		return HGPage{}, ErrHGInvalid
	}
	anchor, err := hgProductState(s.repo.db.QueryRowContext(ctx, q.HGCommercePublicOneSQL, product))
	if err != nil {
		return HGPage{}, hgPublicMissing(err)
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceShopRecommendationsSQL, product, anchor.MerchantID, product)
	if err != nil {
		return HGPage{}, err
	}
	defer rows.Close()
	result := HGPage{List: make([]HGProduct, 0, 4)}
	for rows.Next() {
		p, err := hgScanPage(rows, true, false)
		if err != nil {
			return HGPage{}, err
		}
		p.AuditStatus, p.DraftVersion = "APPROVED", p.PublishedVersion
		result.List = append(result.List, p)
	}
	return result, rows.Err()
}
