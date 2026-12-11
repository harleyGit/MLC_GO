package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

// HGPublishFieldIssue 是只读校验结果；实际提交仍使用统一 HTTP 及业务错误码。
type HGPublishFieldIssue struct {
	Section string `json:"section"` // 表单分区稳定编码。
	Path    string `json:"path"`    // HGDraftInput 字段路径，SKU 指定从 0 开始的下标。
	Message string `json:"message"` // 不包含内部 SQL、其它用户身份或资源归属细节。
}

// HGPublishValidation 即时核对当前工作台填写内容，不创建商品、锁定媒体或生成模板版本。
type HGPublishValidation struct {
	Valid  bool                  `json:"valid"`  // true 表示本次读取快照的校验已通过。
	Issues []HGPublishFieldIssue `json:"issues"` // 当前首个权威校验错误；通过时为空数组。
}

type hgPublishFieldError struct {
	issue HGPublishFieldIssue // 供工作台定位的公开信息。
	cause error               // 保留原业务错误链及 HTTP 约定。
}

func (err *hgPublishFieldError) Error() string { return err.issue.Message }
func (err *hgPublishFieldError) Unwrap() error { return err.cause }

func hgPublishIssue(section, path, message string, cause error) error {
	return &hgPublishFieldError{issue: HGPublishFieldIssue{Section: section, Path: path, Message: message}, cause: cause}
}

// HGValidateNewPublish 对新商品工作稿只做预检；该路由不能验证或编辑已有商品。
func (h *HGHandler) HGValidateNewPublish(w http.ResponseWriter, r *http.Request) {
	h.hgValidatePublish(w, r, "")
}

// HGValidateEditPublish 预检本店已有商品的修改，要求与正式写入相同的商品 ID 和版本。
func (h *HGHandler) HGValidateEditPublish(w http.ResponseWriter, r *http.Request) {
	hgProductID := r.URL.Query().Get("productId")
	if !hgID(hgProductID) {
		hgError(w, r, ErrHGInvalid)
		return
	}
	h.hgValidatePublish(w, r, hgProductID)
}

func (h *HGHandler) hgValidatePublish(w http.ResponseWriter, r *http.Request, hgProductID string) {
	hgUserID, hgOK := hgAuth(w, r)
	if !hgOK {
		return
	}
	var hgDraft HGDraftInput
	if !hgDecodeLimit(w, r, &hgDraft, 1<<20) {
		return
	}
	hgCtx, hgCancel := hgContext(r)
	defer hgCancel()
	hgResult, hgErr := h.service.HGValidatePublishDraft(hgCtx, hgUserID, hgProductID, hgDraft)
	hgCommerceResult(w, r, hgResult, hgErr)
}

// HGValidatePublishDraft 复用实际保存的模板、SKU 和素材约束；所有查询使用同一只读快照。
func (s *HGService) HGValidatePublishDraft(ctx context.Context, user, product string, draft HGDraftInput) (HGPublishValidation, error) {
	if user == "" || (product != "" && !hgID(product)) {
		return HGPublishValidation{}, ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return HGPublishValidation{}, err
	}
	defer tx.Rollback()
	merchant, pinnedFrom, err := hgPublishValidationScope(ctx, tx, user, product, draft)
	if err != nil {
		return HGPublishValidation{}, err
	}
	if err = hgCheckPublishInput(ctx, tx, user, product, merchant, draft, pinnedFrom); err != nil {
		var field *hgPublishFieldError
		if errors.As(err, &field) {
			return HGPublishValidation{Issues: []HGPublishFieldIssue{field.issue}}, nil
		}
		return HGPublishValidation{}, err
	}
	return HGPublishValidation{Valid: true, Issues: []HGPublishFieldIssue{}}, nil
}

func hgPublishValidationScope(ctx context.Context, tx *sql.Tx, user, product string, d HGDraftInput) (string, uint64, error) {
	if product == "" {
		return hgWorkspaceScope(ctx, tx, q.HGCommerceOwnerSQL, user, "")
	}
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerSQL, product, user), product)
	if err != nil {
		return "", 0, err
	}
	if p.Version != d.ExpectedVersion || p.AuditStatus == "PENDING" || hgFrozenSale(p.SaleStatus) {
		return "", 0, ErrHGConflict
	}
	oldCategory, oldKind, oldTemplate, err := hgReadVersionTemplate(ctx, tx, product, p.DraftVersion, p.CategoryID)
	if err != nil {
		return "", 0, err
	}
	if (oldTemplate == 0 && p.PublishedVersion != 0) || (oldTemplate != 0 && oldKind != d.ProductType) {
		return "", 0, ErrHGInvalid
	}
	if oldCategory == d.CategoryID && oldTemplate == d.TemplateVersion {
		return p.MerchantID, p.DraftVersion, nil
	}
	return p.MerchantID, 0, nil
}

func hgCheckPublishInput(ctx context.Context, tx *sql.Tx, user, product, merchant string, draft HGDraftInput, pinnedFrom uint64) error {
	if draft.TemplateVersion == 0 {
		return hgPublishIssue("category", "templateVersion", "请先读取已发布的类目模板。", ErrHGTemplateInvalid)
	}
	if err := hgValidateDraft(draft, product != ""); err != nil {
		return hgPublishValidationError(err, "basic", "title", "请核对商品基础信息和展示配置。")
	}
	var category string
	err := tx.QueryRowContext(ctx, q.HGCommerceShopCategoryAllowedSQL, merchant, draft.CategoryID).Scan(&category)
	if errors.Is(err, sql.ErrNoRows) {
		return hgPublishIssue("category", "categoryId", "请选择当前店铺可经营的叶子类目。", ErrHGCategoryNotAllowed)
	}
	if err != nil {
		return err
	}
	template, keepOldSKUs, err := hgDraftTemplate(ctx, tx, draft, pinnedFrom, false)
	if err != nil {
		return hgPublishValidationError(err, "category", "templateVersion", "类目模板已更新，请核对并应用新模板。")
	}
	_, rows, err := hgBuildStructuredVersion(draft, template)
	if err != nil {
		return hgPublishValidationError(err, "attributes", "attributes", "请核对类目属性、规格和组合是否符合已发布模板。")
	}
	if keepOldSKUs {
		if err = hgEnsureSameSKUSet(ctx, tx, product, pinnedFrom, rows); err != nil {
			return hgPublishValidationError(err, "category", "templateVersion", "修改历史规格组合需要先升级到当前类目模板。")
		}
	}
	if draft.ProductType == HGMembershipCard {
		if err = hgValidatePlans(ctx, tx, merchant, rows); err != nil {
			return hgPublishValidationError(err, "skus", "skus", "请选择本人店铺的有效会员权益方案及版本。")
		}
	}
	if _, err = hgValidatePresentationSpecs(draft.Presentation, template, rows); err != nil {
		return hgPublishValidationError(err, "skus", "presentation.specImages", "请检查默认规格及规格值图片是否对应已选组合。")
	}
	if draft.Presentation != nil && draft.Presentation.VideoSubmissionID != "" {
		if _, err = hgOwnProductVideo(ctx, tx, user, draft.Presentation.VideoSubmissionID); err != nil {
			return hgPublishValidationError(err, "media", "presentation.videoSubmissionId", "请选择本人已审核公开的短 MP4 稿件。")
		}
	}
	urls, err := hgValidatePresentation(draft)
	if err != nil {
		return hgPublishValidationError(err, "description", "presentation.document", "请核对装修区块和素材引用。")
	}
	raw, _ := json.Marshal(urls)
	var count int
	if err = tx.QueryRowContext(ctx, q.HGCommerceValidatePresentationMediaSQL, string(raw), user, product).Scan(&count); err != nil {
		return err
	}
	if count != len(urls) {
		return hgPublishIssue("media", "imageURLs", "存在未就绪或不可用于本商品的素材，请重新选择并保存。", ErrHGAttributeInvalid)
	}
	return nil
}

func hgPublishValidationError(err error, section, path, message string) error {
	var field *hgPublishFieldError
	if errors.As(err, &field) {
		return err
	}
	if errors.Is(err, ErrHGInvalid) || errors.Is(err, ErrHGTemplateInvalid) || errors.Is(err, ErrHGTemplateChanged) ||
		errors.Is(err, ErrHGAttributeInvalid) || errors.Is(err, ErrHGAttributeRequired) {
		return hgPublishIssue(section, path, message, err)
	}
	definition := hgerrors.Resolve(err)
	switch definition.Code {
	case hgerrors.HGMallSKUCombinationDuplicate, hgerrors.HGMallSKULimitExceeded:
		return hgPublishIssue("skus", "skus", definition.Message, err)
	case hgerrors.HGMallMembershipPlanInvalid:
		return hgPublishIssue(section, path, message, err)
	}
	return err
}
