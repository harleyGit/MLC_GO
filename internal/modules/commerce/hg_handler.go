package commerce

import (
	user "MLC_GO/internal/pkg/hg_context"
	resp "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HGHandler 实现商品发布及隔离的正式、模拟订单，正式渠道未装配时拒绝结算。
type HGHandler struct {
	service    *HGService        // 发布、审核与归属校验入口。
	media      *HGMediaStore     // 独立生产 CNY 图片资产管理入口。
	orders     *HGOrderStore     // 与商品、统一订单共用的 MySQL 池；nil 表示交易入口不可用。
	formal     *HGFormalCheckout // 正式渠道适配；未装配或 debug 时不可用。
	simulation *HGSimTradeStore  // 经隔离环境和数据库登记验证的模拟交易；普通实例为 nil。
}

// HGNewHandler 装配商品和媒体入口，不访问外部服务。
func HGNewHandler(service *HGService, media *HGMediaStore) *HGHandler {
	return &HGHandler{service: service, media: media}
}

// HGWithOrderStore 仅装配共库交易存储，不放宽环境或支付权限。
func (h *HGHandler) HGWithOrderStore(store *HGOrderStore) *HGHandler { h.orders = store; return h }

// HGWithFormalCheckout 装配受环境控制的正式结算，不能用 debug handler 代替。
func (h *HGHandler) HGWithFormalCheckout(checkout *HGFormalCheckout) *HGHandler {
	h.formal = checkout
	return h
}

func hgAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := user.CurrentUserID(r)
	if !ok {
		resp.FailTokenInvalid(w, r, "登录状态无效")
	}
	return id, ok
}

func hgDecode(w http.ResponseWriter, r *http.Request, value any) bool {
	return hgDecodeLimit(w, r, value, 256<<10)
}

func hgDecodeLimit(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		hgError(w, r, ErrHGInvalid)
		return false
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		hgError(w, r, ErrHGInvalid)
		return false
	}
	return true
}

func hgError(w http.ResponseWriter, r *http.Request, err error) {
	var typed *hgerrors.AppError
	if errors.As(err, &typed) {
		def := hgerrors.Resolve(err)
		code := resp.InvalidParam.Code
		if def.HTTPStatus == http.StatusForbidden {
			code = resp.Forbidden.Code
		}
		if def.HTTPStatus >= http.StatusInternalServerError {
			code = resp.InternalError.Code
		}
		message := def.Message
		if errors.Is(err, ErrHGStock) {
			message = ErrHGStock.Error()
		}
		resp.HGFailError(w, r, def.HTTPStatus, resp.HGErrorResult{Code: code, Message: message}, err)
		return
	}
	status, message := http.StatusInternalServerError, "人民币商品服务暂不可用"
	var business hgerrors.Code
	switch {
	case errors.Is(err, ErrHGTemplateChanged):
		business = hgerrors.HGMallCategoryTemplateChanged
	case errors.Is(err, ErrHGTemplateInvalid):
		business = hgerrors.HGMallCategoryTemplateInvalid
	case errors.Is(err, ErrHGAttributeRequired):
		business = hgerrors.HGMallAttributeRequired
	case errors.Is(err, ErrHGAttributeInvalid):
		business = hgerrors.HGMallAttributeInvalid
	case errors.Is(err, hgErrAttributeSKUInUse):
		business = hgerrors.HGMallAttributeSKUInUse
	case errors.Is(err, ErrHGCategoryNotAllowed):
		business = hgerrors.HGMallCategoryNotAllowed
	case errors.Is(err, ErrHGCategoryIDInvalid):
		status, message = http.StatusBadRequest, "类目 ID 无效：填写 1-64 位 ASCII 字母、数字、连字符或下划线"
	case errors.Is(err, ErrHGCategoryIDConflict):
		status, message = http.StatusConflict, "类目 ID 已被占用（可能是已有父类目或已停用类目）：请更换 categoryId，或保持原名称、上级类目和图片后重试"
	case errors.Is(err, ErrHGCategoryIDEditConflict):
		status, message = http.StatusConflict, "类目 ID 无法修改：该类目已有商品；可继续修改名称、上级类目和图片"
	case errors.Is(err, ErrHGCategoryDeleteConflict):
		status, message = http.StatusConflict, "类目无法删除：请先处理其启用子类目和关联商品"
	case errors.Is(err, ErrHGCategoryEditConflict):
		status, message = http.StatusConflict, "有子类目的类目只能修改名称和图片，不能修改 ID 或上级类目"
	case errors.Is(err, ErrHGCategoryNameInvalid):
		status, message = http.StatusBadRequest, "类目名称无效：填写 1-64 个字符，不能包含尖括号或换行"
	case errors.Is(err, ErrHGCategoryParentInvalid):
		status, message = http.StatusBadRequest, "上级类目无效：最多五级，不能将已有商品的叶子变成父类目，普通类目不能挂在需资质类目下"
	case errors.Is(err, ErrHGCategoryImageInvalid):
		status, message = http.StatusBadRequest, "类目图片无效：只能绑定当前管理员已上传且未被其他类目使用的图片"
	case errors.Is(err, ErrHGInvalid):
		status, message = http.StatusBadRequest, "商品参数无效"
		if r.Method == http.MethodPost && r.URL.Path == "/admin/categories" {
			message = "类目参数无效：请提交 JSON 的 categoryId（1-64 位安全 ASCII 业务 ID）、name（1-64 字符）、可选 parentId（有效的上级类目 ID）、regulated（布尔值）和可选 imageURL（本管理员已上传图片）；上级需启用且层级低于五级"
		}
	case errors.Is(err, ErrHGForbidden):
		status, message = http.StatusForbidden, resp.HGPermissionError("需具备相应操作权限或满足本人商品/订单归属条件", "").Message
	case errors.Is(err, ErrHGMerchantRequired):
		status, message = http.StatusForbidden, resp.HGPermissionError("需要已批准的商家身份（mall_merchant.status=1）；平台类目请由具备 mall:merchant:review 权限的审核员使用 GET /api/v1/commerce/admin/categories", "").Message
	case errors.Is(err, ErrHGConflict):
		status, message = http.StatusConflict, "商品状态、规格或版本已变化"
	case errors.Is(err, ErrHGStock):
		business = hgerrors.HGMallPurchaseUnavailable
		status, message = http.StatusConflict, "库存不足或商品不可购买"
	case errors.Is(err, ErrHGPaymentUnavailable):
		business = hgerrors.HGPaymentChannelUnavailable
		status, message = http.StatusServiceUnavailable, "交易渠道未验收，当前操作未开放"
	case errors.Is(err, sql.ErrNoRows):
		status, message = http.StatusNotFound, "商品或类目不存在"
	}
	if business != 0 && status == http.StatusInternalServerError {
		def := business.Definition()
		status, message = def.HTTPStatus, def.Message
	}
	code := resp.InvalidParam.Code
	if status == http.StatusForbidden {
		code = resp.Forbidden.Code
	}
	if status >= 500 {
		code = resp.InternalError.Code
	}
	legacy := resp.HGErrorResult{Code: code, Message: message}
	if business != 0 {
		hgBusinessErr := hgerrors.Wrap(business, err)
		var hgField *hgPublishFieldError
		if (business == hgerrors.HGMallAttributeInvalid || business == hgerrors.HGMallAttributeRequired) && errors.As(err, &hgField) {
			legacy.Message = hgField.issue.Message
			resp.HGFailValidationError(w, r, legacy, hgBusinessErr)
			return
		}
		resp.HGFailError(w, r, status, legacy, hgBusinessErr)
		return
	}
	resp.HGFailStatus(w, r, status, legacy)
}

func hgContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 5*time.Second)
}

func hgVersion(text string) (uint64, error) {
	if text == "" || len(text) > 20 || text[0] == '0' {
		return 0, ErrHGInvalid
	}
	for _, c := range text {
		if c < '0' || c > '9' {
			return 0, ErrHGInvalid
		}
	}
	v, err := strconv.ParseUint(text, 10, 64)
	if err != nil || v == 0 {
		return 0, ErrHGInvalid
	}
	return v, nil
}

// HGCategories 获取当前商家可经营的普通叶子类目；未申请资质时不可发布受监管商品。
func (h *HGHandler) HGCategories(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	items, err := h.service.HGCategories(ctx, id)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}

// HGAdminCategories 供具备商城审核权限的管理员读取平台类目，不要求商家入驻。
func (h *HGHandler) HGAdminCategories(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if r.URL.Query().Get("view") == "page" {
		page, err := h.service.HGAdminCategoryPage(ctx, id, r.URL.Query().Get("cursor"))
		hgCommerceResult(w, r, page, err)
		return
	}
	items, err := h.service.HGAdminCategories(ctx, id, r.URL.Query().Get("parentId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}

// HGAdminShopCategoryPolicy 查询或替换指定已批准店铺的经营名单。
func (h *HGHandler) HGAdminShopCategoryPolicy(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	input := HGShopCategoryPolicy{MerchantID: r.URL.Query().Get("merchantId")}
	write := r.Method == http.MethodPost
	if write {
		var body struct {
			MerchantID  string          `json:"merchantId"`  // 目标已批准店铺。
			Version     uint32          `json:"version"`     // 当前经营配置版本。
			CategoryIDs json.RawMessage `json:"categoryIds"` // 必须明确提供，null 和空数组含义不同。
		}
		if !hgDecodeLimit(w, r, &body, 20<<10) {
			return
		}
		if body.CategoryIDs == nil || json.Unmarshal(body.CategoryIDs, &input.CategoryIDs) != nil {
			hgError(w, r, ErrHGInvalid)
			return
		}
		input.MerchantID, input.Version = body.MerchantID, body.Version
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	result, err := h.service.HGShopCategoryPolicy(ctx, actor, input, write)
	hgCommerceResult(w, r, result, err)
}

// HGPublicCategories 读取普通类目的根节点或指定父节点的直属子节点；无需审核权限。
func (h *HGHandler) HGPublicCategories(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if r.URL.Query().Get("view") == "publish" {
		items, err := h.service.HGPublishCategories(ctx, id, r.URL.Query().Get("cursor"))
		if err != nil {
			hgError(w, r, err)
			return
		}
		resp.SuccessResult(w, r, items)
		return
	}
	items, err := h.service.HGPublicCategories(ctx, id, r.URL.Query().Get("parentId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}

// HGCreateCategory 由具有商城审核权的管理员维护平台类目，禁止客户端伪造资质。
func (h *HGHandler) HGCreateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req HGCategoryRequest
	if !hgDecode(w, r, &req) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGCreateCategory(ctx, id, req)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGDeleteCategory 停用无子类目、无关联商品的平台类目；保留历史行和图片绑定。
func (h *HGHandler) HGDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var request HGCategoryDeleteRequest
	if !hgDecode(w, r, &request) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGDeleteCategory(ctx, id, request); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

// HGEditCategory 修改普通类目；有子类目时仅允许修改名称和图片，已有商品时 ID 保持不变。
func (h *HGHandler) HGEditCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var request HGCategoryEditRequest
	if !hgDecode(w, r, &request) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGEditCategory(ctx, id, r.URL.Query().Get("categoryId"), request)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGUploadCategoryImage 审核员专用图片上传，商品商家上传接口不接受管理员身份替代。
func (h *HGHandler) HGUploadCategoryImage(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := h.service.hgReviewAllowed(ctx, id); err != nil {
		hgError(w, r, err)
		return
	}
	if r.ContentLength <= 0 || r.ContentLength > 5<<20 {
		hgError(w, r, ErrHGInvalid)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	url, err := h.media.HGUploadCategory(ctx, id, strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ext"))), r.Body, r.ContentLength)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct {
		ImageURL string `json:"imageURL"` // 可绑定的管理员类目图片 URL。
	}{url})
}

// HGUnusedCategoryImages 列出审核员本人未绑定的图片，避免中断后占满上传额度。
func (h *HGHandler) HGUnusedCategoryImages(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.hgReviewAllowed(ctx, id); err != nil {
		hgError(w, r, err)
		return
	}
	urls, err := h.media.HGUnusedCategoryImages(ctx, id)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct {
		ImageURLs []string `json:"imageURLs"` // 本人尚未绑定的 URL，最多 20 张。
	}{urls})
}

// HGDeleteUnusedCategoryImage 释放本人尚未绑定的类目图片，已绑定图片不可删除。
func (h *HGHandler) HGDeleteUnusedCategoryImage(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var request struct {
		ImageURL string `json:"imageURL"` // 要释放的本人未绑定图片 URL。
	}
	if !hgDecode(w, r, &request) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.hgReviewAllowed(ctx, id); err != nil {
		hgError(w, r, err)
		return
	}
	if err := h.media.HGDeleteUnusedCategoryImage(ctx, id, request.ImageURL); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

// HGCreateDraft 绑定商家幂等键；同键不同正文不创建第二个商品。
func (h *HGHandler) HGCreateDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !hgID(key) {
		hgError(w, r, ErrHGInvalid)
		return
	}
	var req HGDraftInput
	if !hgDecodeLimit(w, r, &req, 1<<20) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGCreateDraft(ctx, id, key, req)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGEditDraft 仅允许本人按版本修改草稿或生成新的待审内容版本。
func (h *HGHandler) HGEditDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	productID := r.URL.Query().Get("productId")
	var req HGDraftInput
	if !hgDecodeLimit(w, r, &req, 1<<20) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGEditDraft(ctx, id, productID, req)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

func hgDecisionBody(w http.ResponseWriter, r *http.Request) (string, uint64, bool) {
	var req struct {
		ProductID       string `json:"productId"`
		ExpectedVersion uint64 `json:"expectedVersion"`
	}
	if !hgDecode(w, r, &req) {
		return "", 0, false
	}
	if !hgID(req.ProductID) || req.ExpectedVersion == 0 {
		hgError(w, r, ErrHGInvalid)
		return "", 0, false
	}
	return req.ProductID, req.ExpectedVersion, true
}

// HGSubmit 把本人草稿提交审核；上架必须在审批成功后另行执行。
func (h *HGHandler) HGSubmit(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	productID, version, ok := hgDecisionBody(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGSubmit(ctx, id, productID, version, r.Header.Get("Idempotency-Key")); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

// HGReview 严格校验审核权和自审；拒绝必须包含原因，审核记录写入版本快照。
func (h *HGHandler) HGReview(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req struct {
		ProductID       string `json:"productId"`                 // 管理员选择的商品编号。
		Approve         bool   `json:"approve"`                   // true 批准、false 驳回。
		Reason          string `json:"reason"`                    // 驳回必填，批准必须留空。
		ExpectedVersion uint64 `json:"expectedVersion,omitempty"` // 审核员已经核对的商品版本；旧商品可缺省。
	}
	if !hgDecode(w, r, &req) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGReview(ctx, id, req.ProductID, req.Approve, req.Reason, req.ExpectedVersion); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

// HGPublish 已审批商品明确上架；审核期间旧的在售版本可继续展示。
func (h *HGHandler) HGPublish(w http.ResponseWriter, r *http.Request) { h.hgSale(w, r, true) }

// HGUnpublish 本店下架，不改变历史订单快照。
func (h *HGHandler) HGUnpublish(w http.ResponseWriter, r *http.Request) { h.hgSale(w, r, false) }

// HGArchive 永久停止本人商品公开展示，保留审核历史与图片绑定，不提供恢复入口。
func (h *HGHandler) HGArchive(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	productID, version, ok := hgDecisionBody(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGArchive(ctx, id, productID, version); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

func (h *HGHandler) hgSale(w http.ResponseWriter, r *http.Request, publish bool) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	productID, version, ok := hgDecisionBody(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGSetSale(ctx, id, productID, version, publish, r.Header.Get("Idempotency-Key")); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

func (h *HGHandler) hgList(w http.ResponseWriter, r *http.Request, scope string) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	params := r.URL.Query()
	var page HGPage
	var err error
	if scope == "public" {
		if params.Get("view") == "shop" {
			page, err = h.service.HGShopRecommendations(ctx, id, params.Get("productId"))
			hgCommerceResult(w, r, page, err)
			return
		}
		category := params.Get("categoryId")
		if specs, exists := params["specs"]; exists {
			if len(specs) != 1 {
				hgError(w, r, ErrHGAttributeInvalid)
				return
			}
			page, err = h.service.HGSearchProducts(ctx, category, params.Get("filterType"), params.Get("cursor"), specs[0])
		} else {
			page, err = h.service.HGList(ctx, id, params.Get("cursor"), scope, category)
		}
	} else {
		page, err = h.service.HGList(ctx, id, params.Get("cursor"), scope)
	}
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, page)
}

// HGList 仅展示在售且有已审核版本的生产人民币商品，不支持结算。
func (h *HGHandler) HGList(w http.ResponseWriter, r *http.Request) { h.hgList(w, r, "public") }

// HGMine 本店按 ID 倒序游标读取所有审核状态商品，最多20条。
func (h *HGHandler) HGMine(w http.ResponseWriter, r *http.Request) { h.hgList(w, r, "mine") }

// HGPending 仅平台审核员读取待审有界列表。
func (h *HGHandler) HGPending(w http.ResponseWriter, r *http.Request) { h.hgList(w, r, "review") }

func (h *HGHandler) hgDetail(w http.ResponseWriter, r *http.Request, scope string) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	var item HGProduct
	var err error
	productID := r.URL.Query().Get("productId")
	view := r.URL.Query().Get("view")
	if scope == "public" && (view == "content" || view == "video") {
		version, parseErr := strconv.ParseUint(r.URL.Query().Get("publishedVersion"), 10, 64)
		if parseErr != nil {
			hgError(w, r, ErrHGInvalid)
			return
		}
		if view == "video" {
			path, err := h.service.HGPublishedProductVideo(ctx, id, productID, version)
			hgCommerceResult(w, r, struct {
				URL string `json:"videoURL"` // 仅当同一商品版本及稿件仍可公开时返回媒体地址。
			}{URL: path}, err)
			return
		}
		content, err := h.service.HGPublishedPresentation(ctx, id, productID, version)
		hgCommerceResult(w, r, content, err)
		return
	}
	if scope == "public" && view == "summary" {
		item, err = h.service.HGSummary(ctx, id, productID)
	} else {
		item, err = h.service.HGDetail(ctx, id, productID, scope)
	}
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGDetail 只读取线上版本。
func (h *HGHandler) HGDetail(w http.ResponseWriter, r *http.Request) { h.hgDetail(w, r, "public") }

// HGMineDetail 本人可读取尚未审核的完整草稿。
func (h *HGHandler) HGMineDetail(w http.ResponseWriter, r *http.Request) { h.hgDetail(w, r, "mine") }

// HGPendingDetail 供审核员查看待审版本，不按公开目录透出。
func (h *HGHandler) HGPendingDetail(w http.ResponseWriter, r *http.Request) {
	h.hgDetail(w, r, "review")
}

// HGImage 按媒体场景校验并上传；旧调用方继续使用 5 MiB 上限。
func (h *HGHandler) HGImage(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ext := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ext")))
	purpose := r.URL.Query().Get("purpose")
	limit := int64(5 << 20)
	if purpose != "" {
		limit = hgProductImageBytes
	}
	if r.ContentLength <= 0 || r.ContentLength > limit {
		hgError(w, r, ErrHGInvalid)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	var url string
	var err error
	if purpose == "" {
		url, err = h.media.HGUpload(ctx, id, ext, r.Body, r.ContentLength)
	} else {
		url, err = h.media.HGUploadProductImage(ctx, id, purpose, ext, r.Body, r.ContentLength)
	}
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct {
		ImageURL string `json:"imageURL"`
	}{url})
}

// HGUnusedImages 默认返回本人未绑定图片 URL，view=workspace 用于选图，view=page 用于管理和清理。
func (h *HGHandler) HGUnusedImages(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	hgParams := r.URL.Query()
	if hgParams.Get("view") == "page" {
		hgPage, err := h.media.HGUnusedPage(ctx, id, hgParams.Get("cursor"))
		if err != nil {
			hgError(w, r, err)
			return
		}
		resp.SuccessResult(w, r, hgPage)
		return
	}
	urls, err := h.media.HGUnused(ctx, id, hgParams.Get("view") == "workspace")
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct {
		ImageURLs []string `json:"imageURLs"`
	}{urls})
}

// HGDeleteUnusedImage 仅允许删除本人尚未绑定商品的临时图片。
func (h *HGHandler) HGDeleteUnusedImage(w http.ResponseWriter, r *http.Request) {
	id, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req struct {
		ImageURL string `json:"imageURL"`
	}
	if !hgDecode(w, r, &req) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.media.HGDeleteUnused(ctx, id, req.ImageURL); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}
