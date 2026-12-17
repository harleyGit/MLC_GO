package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	hgPublishGalleryMax = 10        // 新工作台展示图上限；旧发布协议保持 5。
	hgPublishAssetMax   = 100       // 一个版本中授权的不同商品图片总数。
	hgPublishDocBytes   = 256 << 10 // 装修协议与资源元数据使用独立有界大小。
	hgDetailImageAltMax = 500       // 单张详情图说明的 Unicode 字符上限。
)

// HGProductPresentation 是商品内容版本的结构化展示协议，非价格、库存或售后定价输入。
type HGProductPresentation struct {
	SchemaVersion     int                            `json:"schemaVersion"`               // 展示协议仅支持版本 1。
	SellingPoints     []string                       `json:"sellingPoints,omitempty"`     // 最多 5 个短卖点，每个最多 40 字。
	Keywords          []string                       `json:"keywords,omitempty"`          // 商家搜索词，最多 10 个，公开详情不返回。
	MerchantCode      string                         `json:"merchantCode,omitempty"`      // 商家商品编码，最长 64 字符，仅商家与审核视图可见。
	GalleryAlt        map[string]string              `json:"galleryAlt,omitempty"`        // 已授权轮播图 URL 到无障碍文案。
	SpecImages        []HGProductSpecImage           `json:"specImages,omitempty"`        // 规格值图片，依模板顺序作为 SKU 专图之后的回退。
	DefaultSpec       []HGSpecPair                   `json:"defaultSpec,omitempty"`       // 草稿选定的默认规格组合；缺省沿用有货低价规则。
	DefaultSKUID      string                         `json:"defaultSkuId,omitempty"`      // 服务端根据对应组合解析的稳定 SKU ID。
	Delivery          *HGProductDelivery             `json:"delivery,omitempty"`          // 仅实物填写；旧版本缺省时使用结算默认规则。
	AfterSales        string                         `json:"afterSales,omitempty"`        // 商家服务说明，纯文本，不更改平台退换货资格。
	Document          *HGProductDocument             `json:"document,omitempty"`          // 白名单装修文档；旧商品使用原纯文本介绍。
	Media             map[string]HGCommerceImageInfo `json:"media,omitempty"`             // 由服务端回填已授权图片的缩放信息，写入请求必须省略。
	VideoSubmissionID string                         `json:"videoSubmissionId,omitempty"` // 本人已公开、完成审核的短视频稿件 ID；播放时重新核对状态。
}

// HGProductSpecImage 将允许展示图片的销售属性值映射到同商品图片。
type HGProductSpecImage struct {
	HGSpecPair        // 销售属性及值的稳定 ID，不按显示标签查找。
	ImageURL   string `json:"imageURL"` // 已授权商品图；不接受外链。
}

// HGProductDelivery 是展示用发货规则；配送和可成交条件仍由交易服务确认。
type HGProductDelivery struct {
	DispatchRegion string `json:"dispatchRegion"`       // 国内发货地区纯文本，1–64 字。
	DispatchDays   int    `json:"dispatchDays"`         // 发货时效承诺，1–30 天。
	WeightGram     int    `json:"weightGram,omitempty"` // 可选商品重量，克，0 表示未设置。
}

// HGProductDocument 是受限详情块协议，渲染器只识别白名单类型及属性。
type HGProductDocument struct {
	SchemaVersion int                    `json:"schemaVersion"` // 当前仅允许 1。
	Gap           int                    `json:"gap,omitempty"` // 块间距 CSS 像素，只允许 0、8、16、24、32。
	Blocks        []HGProductDetailBlock `json:"blocks"`        // 保留展示顺序，最多 100 个。
}

// HGProductDetailBlock 只接受文本、图片和平台呈现选项，禁止 HTML、样式与外链。
type HGProductDetailBlock struct {
	ID    string              `json:"blockId"` // 文档内稳定且唯一业务 ID。
	Type  string              `json:"type"`    // 平台支持的结构化组件标识。
	Props HGProductBlockProps `json:"props"`   // 类型相关的内容及展示属性。
}

// HGProductBlockProps 是封闭的块属性集；不同类型只能使用该类型声明的子集。
type HGProductBlockProps struct {
	Text      string   `json:"text,omitempty"`      // 标题、正文或图文说明，最多 2000 字。
	Align     string   `json:"align,omitempty"`     // left/center/right，空为默认。
	Level     int      `json:"level,omitempty"`     // 标题级别 2 或 3；0 为默认。
	ImageURL  string   `json:"imageURL,omitempty"`  // 单图引用归属商品的资源地址。
	ImageURLs []string `json:"imageURLs,omitempty"` // 图片组合每块 2–6 张。
	Alt       string   `json:"alt,omitempty"`       // 图片无障碍说明，可换行，最长 500 字。
	Items     []string `json:"items,omitempty"`     // 卖点列表，最多 10 个。
	Height    int      `json:"height,omitempty"`    // 留白高度，平台分档 8–32 像素。
}

func hgPresentationStrings(values []string, count, maxLength int) bool {
	if len(values) > count {
		return false
	}
	return !slices.ContainsFunc(values, func(value string) bool { return !hgText(value, maxLength, true) })
}

// hgValidatePresentation 限定卖点、履约及装修协议，输出预先去重且有界的授权资源集合。
func hgValidatePresentation(d HGDraftInput) ([]string, error) {
	p := d.Presentation
	if p == nil {
		return d.ImageURLs, nil
	}
	if p.SchemaVersion != 1 || p.Media != nil || p.DefaultSKUID != "" || len(p.DefaultSpec) > hgMaxSaleDimensions {
		return nil, hgPublishIssue("description", "presentation", "商品展示协议不受支持，请刷新发布页。", ErrHGInvalid)
	}
	if p.VideoSubmissionID != "" && !hgID(p.VideoSubmissionID) {
		return nil, hgPublishIssue("media", "presentation.videoSubmissionId", "请选择有效的站内视频稿件。", ErrHGInvalid)
	}
	if !hgPresentationStrings(p.SellingPoints, 5, 40) {
		return nil, hgPublishIssue("basic", "presentation.sellingPoints", "卖点最多 5 条，每条最多 40 个字符，须为纯文本。", ErrHGInvalid)
	}
	if !hgPresentationStrings(p.Keywords, 10, 32) {
		return nil, hgPublishIssue("basic", "presentation.keywords", "关键词最多 10 条，每条最多 32 个字符，须为纯文本。", ErrHGInvalid)
	}
	if !hgText(p.MerchantCode, 64, false) {
		return nil, hgPublishIssue("basic", "presentation.merchantCode", "商家编码须为 64 个字符以内的纯文本。", ErrHGInvalid)
	}
	if !hgLongText(p.AfterSales, 512) {
		return nil, hgPublishIssue("delivery", "presentation.afterSales", "售后说明须为 512 个字符以内的纯文本。", ErrHGInvalid)
	}
	if !hgText(d.Title, 60, true) || utf8.RuneCountInString(d.Title) < 2 {
		return nil, hgPublishIssue("basic", "title", "商品名称需要 2–60 个字符。", ErrHGInvalid)
	}
	if !hgText(d.Subtitle, 120, false) {
		return nil, hgPublishIssue("basic", "subtitle", "副标题最多 120 个字符。", ErrHGInvalid)
	}
	if d.ProductType == HGPhysical {
		if p.Delivery == nil || !hgText(p.Delivery.DispatchRegion, 64, true) {
			return nil, hgPublishIssue("delivery", "presentation.delivery.dispatchRegion", "请填写有效的发货地区。", ErrHGInvalid)
		}
		if p.Delivery.DispatchDays < 1 || p.Delivery.DispatchDays > 30 {
			return nil, hgPublishIssue("delivery", "presentation.delivery.dispatchDays", "发货时效须为 1–30 天。", ErrHGInvalid)
		}
		if p.Delivery.WeightGram < 0 || p.Delivery.WeightGram > 1000000 {
			return nil, hgPublishIssue("delivery", "presentation.delivery.weightGram", "商品重量超出允许范围。", ErrHGInvalid)
		}
	} else if p.Delivery != nil {
		return nil, ErrHGInvalid
	}
	if p.Document == nil && strings.TrimSpace(d.Description) == "" {
		return nil, hgPublishIssue("description", "presentation.document", "请填写商品详情或添加装修区块。", ErrHGInvalid)
	}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > hgPublishDocBytes {
		return nil, ErrHGInvalid
	}
	images := make(map[string]struct{}, hgPublishAssetMax)
	for _, url := range d.ImageURLs {
		images[url] = struct{}{}
	}
	for url, alt := range p.GalleryAlt {
		if _, exists := images[url]; !exists || !hgText(alt, 120, true) {
			return nil, ErrHGInvalid
		}
	}
	if len(p.SpecImages) > hgMaxSaleDimensions*hgMaxTemplateValues {
		return nil, ErrHGInvalid
	}
	for _, spec := range p.SpecImages {
		images[spec.ImageURL] = struct{}{}
	}
	for _, sku := range d.SKUs {
		if sku.ImageURL != "" {
			images[sku.ImageURL] = struct{}{}
		}
	}
	if p.Document != nil {
		if err := hgCollectBlockImages(*p.Document, images); err != nil {
			return nil, hgPublishIssue("description", "presentation.document.blocks", "详情区块或关联图片不符合使用限制。", err)
		}
		if p.VideoSubmissionID == "" && slices.ContainsFunc(p.Document.Blocks, func(block HGProductDetailBlock) bool { return block.Type == "video" }) {
			return nil, hgPublishIssue("media", "presentation.videoSubmissionId", "视频区块须关联已审核公开的商品视频。", ErrHGInvalid)
		}
	}
	if len(images) > hgPublishAssetMax {
		return nil, ErrHGInvalid
	}
	urls := make([]string, 0, len(images))
	for url := range images {
		if url == "" || len(url) > 1024 {
			return nil, ErrHGInvalid
		}
		urls = append(urls, url)
	}
	slices.Sort(urls)
	return urls, nil
}

func hgCollectBlockImages(doc HGProductDocument, images map[string]struct{}) error {
	steps := []int{0, 8, 16, 24, 32}
	if doc.SchemaVersion != 1 || !slices.Contains(steps, doc.Gap) || len(doc.Blocks) == 0 || len(doc.Blocks) > 100 {
		return ErrHGInvalid
	}
	count := 0
	ids := make(map[string]bool, len(doc.Blocks))
	for _, block := range doc.Blocks {
		p := block.Props
		if !hgID(block.ID) || ids[block.ID] ||
			!slices.Contains([]string{"", "left", "center", "right"}, p.Align) || !hgLongText(p.Alt, hgDetailImageAltMax) ||
			!hgLongText(p.Text, 2000) || !hgPresentationStrings(p.Items, 10, 80) {
			return ErrHGInvalid
		}
		ids[block.ID] = true
		if !hgValidBlockProps(block, steps) {
			return ErrHGInvalid
		}
		if p.ImageURL != "" {
			count++
			images[p.ImageURL] = struct{}{}
		}
		for _, url := range p.ImageURLs {
			count++
			images[url] = struct{}{}
		}
		if count > 50 {
			return ErrHGInvalid
		}
	}
	return nil
}

func hgValidBlockProps(block HGProductDetailBlock, steps []int) bool {
	p := block.Props
	if (p.ImageURL != "" && !slices.Contains([]string{"image", "image_text"}, block.Type)) ||
		(len(p.ImageURLs) != 0 && block.Type != "image_grid") || (p.Level != 0 && block.Type != "heading") ||
		(len(p.Items) != 0 && block.Type != "feature_list") || (p.Height != 0 && block.Type != "spacer") {
		return false
	}
	switch block.Type {
	case "heading":
		return hgText(p.Text, 120, true) && (p.Level == 0 || p.Level == 2 || p.Level == 3)
	case "paragraph":
		return strings.TrimSpace(p.Text) != ""
	case "image":
		return p.ImageURL != ""
	case "image_text":
		return p.ImageURL != "" && strings.TrimSpace(p.Text) != ""
	case "image_grid":
		return len(p.ImageURLs) >= 2 && len(p.ImageURLs) <= 6
	case "feature_list":
		return len(p.Items) != 0
	case "spacer":
		return p.Height != 0 && slices.Contains(steps, p.Height)
	case "specifications", "service_guarantee", "divider", "video":
		return true
	default:
		return false
	}
}

// hgValidatePresentationSpecs 核对规格图片和默认组合；只在已有持久 SKU 身份时解析默认 SKU ID。
func hgValidatePresentationSpecs(p *HGProductPresentation, t HGCategoryTemplate, rows []hgSKURevision) (string, error) {
	if p == nil {
		return "", nil
	}
	definitions := make(map[string]HGAttributeDefinition, len(t.Attributes))
	for _, attribute := range t.Attributes {
		definitions[attribute.ID] = attribute
	}
	var defaultSKU string
	if len(p.DefaultSpec) != 0 {
		hash, err := hgDraftSpecHash(p.DefaultSpec, definitions)
		if err != nil {
			return "", err
		}
		key := hex.EncodeToString(hash[:])
		i := slices.IndexFunc(rows, func(row hgSKURevision) bool { return row.Hash == key })
		if i < 0 {
			return "", hgPublishIssue("skus", "presentation.defaultSpec", "默认规格不在本次发布的组合中。", ErrHGAttributeInvalid)
		}
		defaultSKU = rows[i].ID
	}
	pairs := make(map[HGSpecPair]bool)
	for _, row := range rows {
		for _, pair := range row.Pairs {
			if attribute := definitions[pair.AttributeID]; attribute.Kind == "sale" && attribute.ImageEnabled {
				pair.ValueID, _ = hgSpecInputIdentity(attribute, pair.ValueID)
				pairs[pair] = true
			}
		}
	}
	for _, image := range p.SpecImages {
		pair := image.HGSpecPair
		attribute := definitions[pair.AttributeID]
		if hgTypedSaleMeasurement(attribute) {
			if _, valid := attribute.hgLabel(pair.ValueID); !valid {
				return "", ErrHGAttributeInvalid
			}
		}
		pair.ValueID, _ = hgSpecInputIdentity(attribute, pair.ValueID)
		if !pairs[pair] {
			return "", ErrHGAttributeInvalid
		}
		delete(pairs, pair)
	}
	return defaultSKU, nil
}

func hgReadProductPresentation(row interface{ Scan(...any) error }) (*HGProductPresentation, error) {
	var raw []byte
	if err := row.Scan(&raw); err != nil || len(raw) == 0 {
		return nil, err
	}
	var p HGProductPresentation
	return &p, json.Unmarshal(raw, &p)
}

// hgPublicPresentation 去除只用于商家经营的字段。
func hgPublicPresentation(p *HGProductPresentation) *HGProductPresentation {
	if p != nil {
		p.MerchantCode = ""
		p.Keywords = nil
		p.DefaultSpec = nil
	}
	return p
}

// hgWriteProductPresentation 仅绑定读取到的本人资源；外部资产地址无法成为快照。
func hgWriteProductPresentation(ctx context.Context, tx *sql.Tx, user, product string, version uint64, urls []string, p *HGProductPresentation) error {
	if p.VideoSubmissionID != "" {
		if _, err := hgOwnProductVideo(ctx, tx, user, p.VideoSubmissionID); err != nil {
			return err
		}
	}
	raw, _ := json.Marshal(urls)
	if _, err := tx.ExecContext(ctx, q.HGCommerceBindPresentationMediaSQL, raw, product, user, product); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, q.HGCommercePresentationMediaSQL, raw, user, product)
	if err != nil {
		return err
	}
	defer rows.Close()
	p.Media = make(map[string]HGCommerceImageInfo, len(urls))
	count := 0
	for rows.Next() {
		var url string
		var meta []byte
		if err := rows.Scan(&url, &meta); err != nil {
			return err
		}
		count++
		if len(meta) != 0 {
			var image hgStoredCommerceImage
			if err := json.Unmarshal(meta, &image); err != nil {
				return err
			}
			if image.Info.Width > 0 && image.Info.Height > 0 {
				p.Media[url] = image.Info
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(urls) {
		return ErrHGAttributeInvalid
	}
	raw, err = json.Marshal(p)
	if err != nil {
		return err
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGCommercePresentationWriteSQL, raw, product, version))
}

func hgOwnProductVideo(ctx context.Context, db hgTemplateQuerier, owner, submission string) (string, error) {
	var path string
	err := db.QueryRowContext(ctx, q.HGCommerceOwnProductVideoSQL, submission, owner).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrHGAttributeInvalid
	}
	return path, err
}

// HGPublishedProductVideo 从当前公开商品版本和可见稿件解析播放地址，不缓存私有性判断。
func (s *HGService) HGPublishedProductVideo(ctx context.Context, user, product string, version uint64) (string, error) {
	if user == "" || !hgID(product) || version == 0 {
		return "", ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var id sql.NullString
	var owner string
	if err = tx.QueryRowContext(ctx, q.HGCommerceProductVideoReferenceSQL, product, version).Scan(&id, &owner); err != nil {
		return "", hgPublicMissing(err)
	}
	if !id.Valid || !hgID(id.String) {
		return "", hgPublicMissing(sql.ErrNoRows)
	}
	path, err := hgOwnProductVideo(ctx, tx, owner, id.String)
	if errors.Is(err, ErrHGAttributeInvalid) {
		return "", hgPublicMissing(sql.ErrNoRows)
	}
	return path, err
}
