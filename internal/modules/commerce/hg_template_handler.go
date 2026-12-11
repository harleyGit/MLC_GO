package commerce

import (
	resp "MLC_GO/internal/response"
	"errors"
	"net/http"
	"strconv"
)

// HGCategoryTemplate 为发布页读取类目的当前或指定已发布模板。
func (h *HGHandler) HGCategoryTemplate(w http.ResponseWriter, r *http.Request) {
	h.hgTemplateRead(w, r, false)
}

// HGAdminTemplateGET 为平台读最新模板，包括尚未生效的草稿。
func (h *HGHandler) HGAdminTemplateGET(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "editor" {
		actor, ok := hgAuth(w, r)
		if !ok {
			return
		}
		ctx, cancel := hgContext(r)
		defer cancel()
		result, err := h.service.HGReadTemplateEditor(ctx, actor, r.URL.Query().Get("categoryId"), r.URL.Query().Get("productType"))
		hgCommerceResult(w, r, result, err)
		return
	}
	h.hgTemplateRead(w, r, true)
}

func (h *HGHandler) hgTemplateRead(w http.ResponseWriter, r *http.Request, admin bool) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	var version uint64
	if text := query.Get("version"); text != "" {
		var err error
		version, err = strconv.ParseUint(text, 10, 32)
		if err != nil || version == 0 {
			hgError(w, r, ErrHGTemplateInvalid)
			return
		}
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGTemplate(ctx, actor, query.Get("categoryId"), query.Get("productType"), uint32(version), admin)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGAdminTemplateHistory 分页返回指定类目、类型的模板版本时间线。
func (h *HGHandler) HGAdminTemplateHistory(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	var before uint64
	var err error
	if raw := query.Get("before"); raw != "" {
		before, err = strconv.ParseUint(raw, 10, 32)
		if err != nil || before == 0 {
			hgError(w, r, ErrHGTemplateInvalid)
			return
		}
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	result, err := h.service.HGTemplateHistory(ctx, actor, query.Get("categoryId"), query.Get("productType"), uint32(before))
	hgCommerceResult(w, r, result, err)
}

// HGAdminTemplateValidate 预览同一类目和类型的完整编译结果，不写库。
func (h *HGHandler) HGAdminTemplateValidate(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req HGTemplateWrite
	if !hgDecode(w, r, &req) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	result, err := h.service.HGValidateTemplatePreview(ctx, actor, req)
	var issue *hgTemplateConfigError
	if req.ExpectedRevision != nil && errors.As(err, &issue) {
		resp.SuccessResult(w, r, struct {
			Issue HGTemplateConfigIssue `json:"issue"` // 本次只读校验可定位的首个规则问题。
		}{issue.issue})
		return
	}
	hgCommerceResult(w, r, result, err)
}

// HGAdminTemplateSave 保存当前草稿修订或创建下一版，不改变线上表单。
func (h *HGHandler) HGAdminTemplateSave(w http.ResponseWriter, r *http.Request) {
	h.hgTemplateWrite(w, r, false)
}

// HGAdminTemplatePublish 发布版本号匹配的最新模板。
func (h *HGHandler) HGAdminTemplatePublish(w http.ResponseWriter, r *http.Request) {
	h.hgTemplateWrite(w, r, true)
}

func (h *HGHandler) hgTemplateWrite(w http.ResponseWriter, r *http.Request, publish bool) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var request HGTemplateWrite
	if !hgDecode(w, r, &request) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGWriteTemplate(ctx, actor, request, publish)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}
