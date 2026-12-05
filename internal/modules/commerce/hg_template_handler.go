package commerce

import (
	resp "MLC_GO/internal/response"
	"net/http"
	"strconv"
)

// HGCategoryTemplate 为发布页读取类目的当前或指定已发布模板。
func (h *HGHandler) HGCategoryTemplate(w http.ResponseWriter, r *http.Request) {
	h.hgTemplateRead(w, r, false)
}

// HGAdminTemplateGET 为平台读最新模板，包括尚未生效的草稿。
func (h *HGHandler) HGAdminTemplateGET(w http.ResponseWriter, r *http.Request) {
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
		if err != nil || version == 0 || admin {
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

// HGAdminTemplateSave 保存不可变的新模板草稿，不改变线上表单。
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
