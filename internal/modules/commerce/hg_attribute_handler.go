package commerce

import (
	resp "MLC_GO/internal/response"
	"net/http"
	"strings"
)

// HGAttributeList 查询公共属性库；enabled=true 只列可绑定项。
func (h *HGHandler) HGAttributeList(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	ctx, cancel := hgContext(r)
	defer cancel()
	page, err := h.service.HGFilteredAttributeLibraryPage(ctx, actor, query.Get("cursor"), strings.TrimSpace(query.Get("keyword")), query.Get("enabled") == "true",
		HGAttributeLibraryFilter{GroupCode: query.Get("groupCode"), DataType: query.Get("dataType"), Disabled: query.Get("status") == "disabled"})
	hgCommerceResult(w, r, page, err)
}

// HGAttributeDetail 读取指定定义和全部标准值，供运维编辑回填。
func (h *HGHandler) HGAttributeDetail(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	query := r.URL.Query()
	if query.Get("view") == "references" {
		page, err := h.service.HGAttributeTemplateReferences(ctx, actor, query.Get("attributeId"), query.Get("cursor"))
		hgCommerceResult(w, r, page, err)
		return
	}
	item, err := h.service.HGAttributeLibraryDetail(ctx, actor, query.Get("attributeId"))
	hgCommerceResult(w, r, item, err)
}

// HGAttributeGroupList 返回运维分组字典。
func (h *HGHandler) HGAttributeGroupList(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	items, err := h.service.HGAttributeGroups(ctx, actor)
	hgCommerceResult(w, r, items, err)
}

// HGAttributeCreate 按唯一业务编码创建公共属性和随附标准值。
func (h *HGHandler) HGAttributeCreate(w http.ResponseWriter, r *http.Request) {
	h.hgAttributeWrite(w, r, true)
}

// HGAttributeEdit 验证编辑版本并保存公共属性和标准值。
func (h *HGHandler) HGAttributeEdit(w http.ResponseWriter, r *http.Request) {
	h.hgAttributeWrite(w, r, false)
}

func (h *HGHandler) hgAttributeWrite(w http.ResponseWriter, r *http.Request, create bool) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req HGAttributeLibraryItem
	if !hgDecodeLimit(w, r, &req, 64<<10) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGWriteAttributeLibrary(ctx, actor, req, create)
	hgCommerceResult(w, r, item, err)
}

// HGAttributeDelete 只停用定义；不删除已被商品或历史模板引用的数据。
func (h *HGHandler) HGAttributeDelete(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var req struct {
		ID      string `json:"attributeId"` // 字典稳定业务标识。
		Version uint32 `json:"version"`     // 必须匹配管理员看到的版本。
	}
	if !hgDecodeLimit(w, r, &req, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	err := h.service.HGDisableAttributeLibrary(ctx, actor, req.ID, req.Version)
	hgCommerceResult(w, r, struct{}{}, err)
}

func hgCommerceResult(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, result)
}
