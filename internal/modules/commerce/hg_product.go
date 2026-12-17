// Package commerce 提供独立的生产 CNY 商品发布及审核；交易接口未接通时商品只可浏览。
package commerce

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	ErrHGInvalid                = errors.New("商品参数无效")
	ErrHGCategoryIDInvalid      = fmt.Errorf("%w: 类目 ID 无效", ErrHGInvalid)
	ErrHGCategoryIDConflict     = errors.New("类目 ID 已被占用")
	ErrHGCategoryIDEditConflict = errors.New("有关联商品的类目不能修改 ID")
	ErrHGCategoryDeleteConflict = errors.New("类目仍有子类目或关联商品")
	ErrHGCategoryEditConflict   = errors.New("有子类目的类目不能修改 ID 或上级")
	ErrHGCategoryNameInvalid    = fmt.Errorf("%w: 类目名称无效", ErrHGInvalid)
	ErrHGCategoryParentInvalid  = fmt.Errorf("%w: 上级类目无效", ErrHGInvalid)
	ErrHGCategoryImageInvalid   = fmt.Errorf("%w: 类目图片无效", ErrHGInvalid)
	ErrHGForbidden              = errors.New("无商品操作权限")
	ErrHGMerchantRequired       = errors.New("需要已批准的商家身份")
	ErrHGConflict               = errors.New("商品版本或状态冲突")
)

const (
	hgMallCoinParentCategoryID = "VIRT-0013"     // 已启用的普通类目父节点；不存在或层级已满时不返回虚拟入口。
	hgMallCoinCategoryID       = "MALL-COIN-ALL" // 仅导航使用，不写入 commerce_category 或商品表。
	hgMaxCategoryDepth         = 5               // 运行时与 MySQL 层级约束一致；原一级至三级 ID 不变。
)

// HGCategory 是服务端管理的普通类目；管理员可见父子节点，商家仅可见普通叶子节点。
type HGCategory struct {
	ID             string `json:"categoryId"`               // 类目业务 ID，1-64 位 ASCII 字母、数字、连字符或下划线。
	ParentID       string `json:"parentId"`                 // 上级类目业务 ID；空表示一级类目。
	Name           string `json:"name"`                     // 平台类目名称。
	Depth          uint8  `json:"depth"`                    // 所在层级，1-5。
	Regulated      bool   `json:"regulated,omitempty"`      // 运维分页视图：需经营资质，本期禁止 CNY 发布。
	NavigationOnly bool   `json:"navigationOnly,omitempty"` // 运维分页视图：保留浏览，不开放 CNY 履约。
	ImageURL       string `json:"imageURL"`                 // 已绑定的可选类目图片 URL，空表示无图。
	CatalogType    string `json:"catalogType,omitempty"`    // 仅虚拟 M币导航节点返回 MLC_COIN；缺省为普通 CNY 类目，不可作为服务端商品归属依据。
}

// HGCategoryRequest 是平台管理员创建类目的请求；受监管类目创建后仍不可发布。
type HGCategoryRequest struct {
	CategoryID string `json:"categoryId"` // 新类目业务 ID，1-64 位 ASCII 字母、数字、连字符或下划线。
	ParentID   string `json:"parentId"`   // 上级 ID；空表示一级类目。
	Name       string `json:"name"`       // 类目名称，1-64字符。
	Regulated  bool   `json:"regulated"`  // 是否需资质；true 首期禁止销售。
	ImageURL   string `json:"imageURL"`   // 管理员本人已上传的可选类目图片 URL；空表示无图。
}

// HGCategoryDeleteRequest 是平台管理员停用类目的请求；服务端保留历史行及已绑定图片。
type HGCategoryDeleteRequest struct {
	CategoryID string `json:"categoryId"` // 待停用类目业务 ID，1-64 位安全 ASCII 字符。
}

// HGCategoryEditRequest 是平台管理员编辑叶子类目的请求；原 ID 通过查询参数传入。
type HGCategoryEditRequest struct {
	CategoryID string `json:"categoryId"` // 修改后的类目业务 ID，1-64 位安全 ASCII 字符。
	ParentID   string `json:"parentId"`   // 修改后的上级类目 ID；空表示一级类目。
	Name       string `json:"name"`       // 修改后的类目名称，1-64 字符。
	ImageURL   string `json:"imageURL"`   // 修改后的图片 URL；空表示移除图片。
}

// HGSKUInput 是商家草稿 SKU；结构化规格使用稳定 ID，旧稿可继续使用展示键值协议。
type HGSKUInput struct {
	SKUCode               string            `json:"skuCode"`                         // 同商品唯一库存编码，最多 64 位安全 ASCII；结构化规格留空自动分配。
	Specs                 map[string]string `json:"specs"`                           // 旧协议规格展示键值，最多三维；新协议由服务端从模板生成。
	SpecPairs             []HGSpecPair      `json:"specPairs,omitempty"`             // 新协议稳定属性与值 ID；无销售规格时为空。
	PriceCent             int64             `json:"priceCent"`                       // 单买价，人民币分，1-1000000000。
	GroupPriceCent        *int64            `json:"groupPriceCent,omitempty"`        // 拼单价，同单位；空表示未配置，大于零且不高于单买价。
	InitialStock          int64             `json:"initialStock"`                    // 新规格的初始库存，0-100000 件；已有权威库存不覆写。
	ImageURL              string            `json:"imageURL,omitempty"`              // 本次商品已授权展示图之一；空表示回退主图。
	MembershipPlanID      string            `json:"membershipPlanId,omitempty"`      // 会员 SKU 的店铺权益方案 ID；实物为空。
	MembershipPlanVersion uint32            `json:"membershipPlanVersion,omitempty"` // 绑定的权益方案版本；实物为 0。
}

// HGDraftInput 是生产 CNY 商品内容请求；服务端从登录态获取商家身份，不接收商家 ID 或应付金额。
type HGDraftInput struct {
	CategoryID          string                 `json:"categoryId"`                    // 可经营的叶子类目业务 ID。
	ProductType         string                 `json:"productType"`                   // PHYSICAL 实物、MEMBERSHIP_CARD 会员卡。
	Title               string                 `json:"title"`                         // 1-120 字符纯文本。
	Subtitle            string                 `json:"subtitle"`                      // 最多 200 字符纯文本，空表示无副标题。
	Description         string                 `json:"description"`                   // 最多 4096 字符纯文本，空表示无介绍。
	ImageURLs           []string               `json:"imageURLs"`                     // 1-5 张本人上传的资产 URL；首张为主图。
	SKUs                []HGSKUInput           `json:"skus"`                          // 1-500 个选择保留的规格组合；旧协议最多 200。
	TemplateVersion     uint32                 `json:"templateVersion,omitempty"`     // 固定已发布模板；0 为旧协议。
	TemplateFingerprint string                 `json:"templateFingerprint,omitempty"` // 合成模板读回的 SHA-256；不能用于旧协议。
	Attributes          []HGAttributeValue     `json:"attributes,omitempty"`          // 基础及履约属性，以模板 ID 校验。
	CustomSpecs         *HGCustomSpecConfig    `json:"customSpecs,omitempty"`         // 本商品版本的私有销售维度和私有值；没有时省略。
	ExpectedVersion     uint64                 `json:"expectedVersion,omitempty"`     // 编辑必传商品锁版本；创建为 0。
	Presentation        *HGProductPresentation `json:"presentation,omitempty"`        // 新版工作台的展示配置；历史协议省略。
}

// HGSKU 是生产人民币商品详情的销售规格快照；不返回库存可购买保证。
type HGSKU struct {
	HGSKUInput
	SKUID      string `json:"skuId"`                      // SKU 业务 ID，结构化商品的同一规格跨版本保持不变。
	StockKnown bool   `json:"stockInitialized,omitempty"` // 是否已有库存记录；有记录时不得从新版草稿初始化库存。
}

// HGProduct 是生产 CNY 商品视图；公开详情只读取 publishedVersion，商家详情读取 draftVersion。
type HGProduct struct {
	ID               uint64                 `json:"-"`                           // 内部列表游标。
	ProductID        string                 `json:"productId"`                   // 商品业务 ID。
	MerchantID       string                 `json:"merchantId"`                  // 店铺商家业务 ID。
	CategoryID       string                 `json:"categoryId"`                  // 可经营类目业务 ID 字符串。
	CategoryName     string                 `json:"categoryName,omitempty"`      // 详情面包屑使用的公开类目名称；列表摘要可省略。
	Currency         string                 `json:"currency"`                    // 始终为 CNY。
	ProductType      string                 `json:"productType"`                 // PHYSICAL 实物或 MEMBERSHIP_CARD 会员卡。
	AuditStatus      string                 `json:"auditStatus"`                 // DRAFT、PENDING、APPROVED、REJECTED。
	SaleStatus       string                 `json:"saleStatus"`                  // OFF_SHELF、ON_SHELF、DELETED、BANNED。
	Version          uint64                 `json:"version"`                     // 写操作乐观锁版本。
	DraftVersion     uint64                 `json:"draftVersion"`                // 本次待审核内容版本。
	PublishedVersion uint64                 `json:"publishedVersion"`            // 对外已发布内容版本；0表示不可公开。
	Title            string                 `json:"title"`                       // 当前可见版本的标题。
	Subtitle         string                 `json:"subtitle"`                    // 当前可见版本的副标题。
	Description      string                 `json:"description"`                 // 当前可见版本的纯文本介绍。
	ImageURLs        []string               `json:"imageURLs"`                   // 当前可见版本1-5张展示图。
	MinPriceCent     int64                  `json:"minPriceCent"`                // 当前可见版本最低 SKU 单价，人民币分。
	RejectReason     string                 `json:"rejectReason,omitempty"`      // 本人草稿的审核驳回原因，公开列表不返回。
	SKUs             []HGSKU                `json:"skus,omitempty"`              // 详情最多500个 SKU；列表不加载。
	TemplateVersion  uint32                 `json:"templateVersion,omitempty"`   // 本版本固定模板；0 为旧稿。
	Attributes       []HGAttributeValue     `json:"attributes,omitempty"`        // 商家编辑所需原始参数，公开接口不返回。
	CustomSpecs      *HGCustomSpecConfig    `json:"customSpecs,omitempty"`       // 商家回填本商品的私有规格；公开详情不返回管理配置。
	ReviewSpecValues []HGSpecValueReview    `json:"reviewSpecValues,omitempty"`  // 仅返回给已授权审核员，采用待审版本的名称与标准映射。
	AttributeDisplay []HGAttributeDisplay   `json:"attributeDisplay,omitempty"`  // 已确认版本可展示参数。
	ShopName         string                 `json:"shopName,omitempty"`          // 消费者可见店铺名称；内部审核视图可缺省。
	MaxPriceCent     int64                  `json:"maxPriceCent,omitempty"`      // 已启用 SKU 最高卖价，人民币分；未投影时为 0。
	MinGroupPrice    *int64                 `json:"minGroupPriceCent,omitempty"` // 最低拼单展示价，人民币分；未设置为空。
	SKUCount         int                    `json:"skuCount,omitempty"`          // 公共摘要中的规格数量；旧读法未投影时省略。
	MatchedSKUID     string                 `json:"matchedSkuId,omitempty"`      // 仅组合检索返回：同一条匹配全部条件的已发布 SKU。
	Presentation     *HGProductPresentation `json:"presentation,omitempty"`      // 审核版本的展示配置；公开摘要不携带装修正文。
}

// HGPage 是生产 CNY 商品有界游标页；不返回大表 count。
type HGPage struct {
	List       []HGProduct `json:"list"`       // 当前最多20个商品。
	NextCursor string      `json:"nextCursor"` // 最后一条已扫描的内部 ID，规格筛选允许空页续查；无下一页为空。
	HasMore    bool        `json:"hasMore"`    // 是否还有后续记录。
}

// HGReviewer 复用现有 RBAC 审核权限；写事务仍验证审核人与商家不是同一用户。
type HGReviewer interface {
	HasAssetPermission(context.Context, string, string) (bool, error)
}

// HGService 编排校验与商品状态，Repository 负责短事务和归属二次校验。
type HGService struct {
	repo          *HGRepository  // 生产商品 MySQL 仓储。
	reviewer      HGReviewer     // 平台审核权限检查器。
	cache         hgCatalogCache // 已公开商品摘要；为空时直接读 MySQL。
	templateCache hgCatalogCache // 已发布模板；复用 Redis 池但单独限制读写超时。
}

// HGNewService 装配生产 CNY 商品领域，不访问旧商品或 debug 交易表。
func HGNewService(repo *HGRepository, reviewer HGReviewer) *HGService {
	return &HGService{repo: repo, reviewer: reviewer}
}

func hgText(text string, max int, required bool) bool {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > max || (required && strings.TrimSpace(text) == "") || strings.TrimSpace(text) != text {
		return false
	}
	return !strings.ContainsAny(text, "<>\x00\r\n")
}

func hgID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func hgCategoryID(id string) (string, error) {
	if !hgID(id) {
		return "", ErrHGInvalid
	}
	return id, nil
}

func hgCursor(cursor string) (uint64, error) {
	if cursor == "" {
		return math.MaxUint64, nil
	}
	if len(cursor) > 20 || cursor[0] == '0' {
		return 0, ErrHGInvalid
	}
	for _, c := range cursor {
		if c < '0' || c > '9' {
			return 0, ErrHGInvalid
		}
	}
	n, err := strconv.ParseUint(cursor, 10, 64)
	if err != nil || n == 0 {
		return 0, ErrHGInvalid
	}
	return n, nil
}

// hgValidateDraft 验证同版本 SKU 唯一、同维度及笛卡尔积完整性；不以客户端价格作为支付权威。
func hgValidateDraft(d HGDraftInput, editing bool) error {
	if d.TemplateFingerprint != "" && (d.TemplateVersion == 0 || !hgValidTemplateFingerprint(d.TemplateFingerprint)) {
		return ErrHGTemplateInvalid
	}
	if d.TemplateVersion != 0 {
		return hgValidateStructuredDraft(d, editing)
	}
	if d.CustomSpecs != nil || d.Presentation != nil {
		return ErrHGAttributeInvalid // 旧协议不能借用新字段绕过模板约束。
	}
	if _, err := hgCategoryID(d.CategoryID); err != nil {
		return err
	}
	if d.ProductType != "PHYSICAL" || !hgText(d.Title, 120, true) || !hgText(d.Subtitle, 200, false) || !hgText(d.Description, 4096, false) || len(d.ImageURLs) < 1 || len(d.ImageURLs) > 5 || len(d.SKUs) < 1 || len(d.SKUs) > 200 || (editing && d.ExpectedVersion == 0) || (!editing && d.ExpectedVersion != 0) {
		return ErrHGInvalid
	}
	images := make(map[string]bool, len(d.ImageURLs))
	for _, image := range d.ImageURLs {
		if image == "" || len(image) > 1024 || images[image] {
			return ErrHGInvalid
		}
		images[image] = true
	}
	codes := make(map[string]bool, len(d.SKUs))
	combos := make(map[[32]byte]bool, len(d.SKUs))
	dimensions := make(map[string]map[string]bool)
	for i, sku := range d.SKUs {
		if !hgID(sku.SKUCode) || len(sku.SKUCode) > 100 || codes[sku.SKUCode] || sku.PriceCent < 1 || sku.PriceCent > 1000000000 || sku.InitialStock < 0 || sku.InitialStock > 100000 || len(sku.Specs) > 3 {
			return ErrHGInvalid
		}
		if len(d.Attributes) != 0 || len(sku.SpecPairs) != 0 || sku.GroupPriceCent != nil || sku.ImageURL != "" || sku.MembershipPlanID != "" || sku.MembershipPlanVersion != 0 {
			return ErrHGTemplateInvalid
		}
		codes[sku.SKUCode] = true
		if i == 0 {
			for name := range sku.Specs {
				dimensions[name] = make(map[string]bool)
			}
		}
		if len(sku.Specs) != len(dimensions) {
			return ErrHGInvalid
		}
		for name, value := range sku.Specs {
			if !hgText(name, 32, true) || !hgText(value, 64, true) {
				return ErrHGInvalid
			}
			if _, ok := dimensions[name]; !ok {
				return ErrHGInvalid
			}
			dimensions[name][value] = true
		}
		data, _ := json.Marshal(sku.Specs) // Go map 键规范化排序序列化，服务端计算规格哈希。
		hash := sha256.Sum256(data)
		if combos[hash] {
			return ErrHGConflict
		}
		combos[hash] = true
	}
	count := 1
	for _, values := range dimensions {
		count *= len(values)
	}
	if count != len(d.SKUs) {
		return ErrHGInvalid
	}
	return nil
}

// HGCategories 返回平台启用的普通叶子类目；无可经营类目时商家不能提交。
func (s *HGService) HGCategories(ctx context.Context, user string) ([]HGCategory, error) {
	if user == "" {
		return nil, ErrHGForbidden
	}
	return s.repo.HGCategories(ctx, user)
}

// HGAdminCategories 通过平台审核或模板读取权限查看类目，不赋予类目修改或商家身份。
func (s *HGService) HGAdminCategories(ctx context.Context, user string, parentID ...string) ([]HGCategory, error) {
	if err := s.hgAdminCategoryReadAllowed(ctx, user); err != nil {
		return nil, err
	}
	id := ""
	if len(parentID) > 0 {
		id = parentID[0]
	}
	if id != "" && !hgID(id) {
		return nil, ErrHGCategoryIDInvalid
	}
	return s.repo.HGAdminCategories(ctx, id)
}

// HGPublicCategories 只读公开普通类目；调用方仍需登录，不需要管理员或商家身份。
func (s *HGService) HGPublicCategories(ctx context.Context, user, parentID string) ([]HGCategory, error) {
	if user == "" {
		return nil, ErrHGForbidden
	}
	if parentID != "" && !hgID(parentID) {
		return nil, ErrHGCategoryIDInvalid
	}
	return s.repo.HGPublicCategories(ctx, parentID)
}

// HGCreateCategory 仅平台管理员可维护类目；受监管类目保留但不可发布。
func (s *HGService) HGCreateCategory(ctx context.Context, user string, request HGCategoryRequest) (HGCategory, error) {
	if err := s.hgReviewAllowed(ctx, user); err != nil {
		return HGCategory{}, err
	}
	if _, err := hgCategoryID(request.CategoryID); err != nil {
		return HGCategory{}, ErrHGCategoryIDInvalid
	}
	if !hgText(request.Name, 64, true) {
		return HGCategory{}, ErrHGCategoryNameInvalid
	}
	if request.ParentID != "" && !hgValidCategoryParent(request.ParentID) {
		return HGCategory{}, ErrHGCategoryParentInvalid
	}
	if len(request.ImageURL) > 1024 {
		return HGCategory{}, ErrHGCategoryImageInvalid
	}
	return s.repo.HGCreateCategory(ctx, user, request)
}

// HGDeleteCategory 仅允许审核管理员停用无子类目、无关联商品的类目，不物理删除历史数据。
func (s *HGService) HGDeleteCategory(ctx context.Context, user string, request HGCategoryDeleteRequest) error {
	if err := s.hgReviewAllowed(ctx, user); err != nil {
		return err
	}
	if _, err := hgCategoryID(request.CategoryID); err != nil {
		return ErrHGCategoryIDInvalid
	}
	return s.repo.HGDeleteCategory(ctx, user, request.CategoryID)
}

// HGEditCategory 编辑普通叶子类目；已有商品时禁止修改 ID，避免大表关联更新。
func (s *HGService) HGEditCategory(ctx context.Context, user, originalID string, request HGCategoryEditRequest) (HGCategory, error) {
	if err := s.hgReviewAllowed(ctx, user); err != nil {
		return HGCategory{}, err
	}
	if _, err := hgCategoryID(originalID); err != nil {
		return HGCategory{}, ErrHGCategoryIDInvalid
	}
	if _, err := hgCategoryID(request.CategoryID); err != nil {
		return HGCategory{}, ErrHGCategoryIDInvalid
	}
	if !hgText(request.Name, 64, true) {
		return HGCategory{}, ErrHGCategoryNameInvalid
	}
	if request.ParentID != "" && !hgValidCategoryParent(request.ParentID) {
		return HGCategory{}, ErrHGCategoryParentInvalid
	}
	if len(request.ImageURL) > 1024 {
		return HGCategory{}, ErrHGCategoryImageInvalid
	}
	return s.repo.HGEditCategory(ctx, user, originalID, request)
}

// hgValidCategoryParent 限制上级类目 ID 使用与类目主键一致的安全 ASCII 字符集。
func hgValidCategoryParent(id string) bool {
	_, err := hgCategoryID(id)
	return err == nil
}

func (s *HGService) hgReviewAllowed(ctx context.Context, user string) error {
	if user == "" || s.reviewer == nil {
		return ErrHGForbidden
	}
	ok, err := s.reviewer.HasAssetPermission(ctx, user, "mall.merchant.review")
	if err != nil {
		return err
	}
	if !ok {
		return ErrHGForbidden
	}
	return nil
}

// HGCreateDraft 创建可续编草稿，同商家相同 requestId 与正文重放只返回首次商品。
func (s *HGService) HGCreateDraft(ctx context.Context, user, requestID string, d HGDraftInput) (HGProduct, error) {
	if user == "" || !hgID(requestID) {
		return HGProduct{}, ErrHGInvalid
	}
	if err := hgValidateDraft(d, false); err != nil {
		return HGProduct{}, err
	}
	return s.repo.HGCreateDraft(ctx, user, requestID, d)
}

// HGEditDraft 创建新的审核内容版本，线上已发布版本继续供消费者浏览。
func (s *HGService) HGEditDraft(ctx context.Context, user, id string, d HGDraftInput) (HGProduct, error) {
	if user == "" || !hgID(id) {
		return HGProduct{}, ErrHGInvalid
	}
	if err := hgValidateDraft(d, true); err != nil {
		return HGProduct{}, err
	}
	return s.repo.HGEditDraft(ctx, user, id, d)
}

// HGSubmit 将草稿版本提交给平台；消费者仍只读取上次已审核版本。
func (s *HGService) HGSubmit(ctx context.Context, user, id string, version uint64, key ...string) error {
	if user == "" || !hgID(id) || version == 0 {
		return ErrHGInvalid
	}
	return s.repo.HGSubmit(ctx, user, id, version, key...)
}

// HGReview 审核人不得审核自己商品；驳回原因只在拒绝时必填。
func (s *HGService) HGReview(ctx context.Context, user, id string, approve bool, reason string, expected ...uint64) error {
	if err := s.hgReviewAllowed(ctx, user); err != nil {
		return err
	}
	if !hgID(id) || (!approve && !hgText(reason, 256, true)) || (approve && reason != "") {
		return ErrHGInvalid
	}
	return s.repo.HGReview(ctx, user, id, approve, reason, expected...)
}

// HGSetSale 商家只可上架已通过审核的商品；归档后不能重新上架。
func (s *HGService) HGSetSale(ctx context.Context, user, id string, version uint64, publish bool, key ...string) error {
	if user == "" || !hgID(id) || version == 0 {
		return ErrHGInvalid
	}
	return s.repo.HGSetSale(ctx, user, id, version, publish, key...)
}

// HGArchive 永久撤下本人商品，保留审核版本、SKU 与媒体以供历史审计；不删除任何订单事实。
func (s *HGService) HGArchive(ctx context.Context, user, id string, version uint64) error {
	if user == "" || !hgID(id) || version == 0 {
		return ErrHGInvalid
	}
	return s.repo.HGArchive(ctx, user, id, version)
}

// HGList 只读取已发布版本；没有可售库存与支付渠道时商品只供展示，不提供购买 API。
func (s *HGService) HGList(ctx context.Context, user, cursor string, scope string, categoryID ...string) (HGPage, error) {
	if user == "" {
		return HGPage{}, ErrHGForbidden
	}
	if scope != "public" && scope != "mine" && scope != "review" {
		return HGPage{}, ErrHGInvalid
	}
	if scope == "review" {
		if err := s.hgReviewAllowed(ctx, user); err != nil {
			return HGPage{}, err
		}
	}
	id, err := hgCursor(cursor)
	if err != nil {
		return HGPage{}, err
	}
	category := ""
	if len(categoryID) > 0 {
		category = categoryID[0]
	}
	if category != "" && (scope != "public" || !hgID(category)) {
		return HGPage{}, ErrHGCategoryIDInvalid
	}
	return s.repo.HGList(ctx, user, id, scope, category)
}

// HGDetail 按唯一业务 ID 定点查；公开视图不泄露草稿内容。
func (s *HGService) HGDetail(ctx context.Context, user, id string, scope string) (HGProduct, error) {
	if user == "" || !hgID(id) {
		return HGProduct{}, ErrHGInvalid
	}
	if scope != "mine" && scope != "public" && scope != "review" {
		return HGProduct{}, ErrHGInvalid
	}
	if scope == "review" {
		if err := s.hgReviewAllowed(ctx, user); err != nil {
			return HGProduct{}, err
		}
	}
	return s.repo.HGDetail(ctx, user, id, scope)
}

func hgExactlyOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrHGConflict
	}
	return nil
}

func hgPage(items []HGProduct) HGPage {
	page := HGPage{List: items, HasMore: len(items) > 20}
	if page.HasMore {
		page.List = items[:20]
		page.NextCursor = fmt.Sprint(page.List[19].ID)
	}
	return page
}
