package iam

import (
	HGResponsePackage "MLC_GO/internal/response"
	"errors"
	"net/http"
	"strconv"
)

// HGCreateScopeResourceRequest 是六类 IAM 占位资源登记协议；不接受客户端自选 ID、owner 或状态。
type HGCreateScopeResourceRequest struct {
	ScopeType string `json:"scopeType"` // 六类已接入 IAM 登记的作用域编码，不能使用 global/shop/org。
	Name      string `json:"name"`      // 资源显示名称；1-128 字符，不能作为业务权威实体证明。
}

// HGCreateBusinessScope 从权威用户/组织验证归属后，原子建立业务实体和 IAM 资源；不转换历史占位记录。
func (h *HGHandler) HGCreateBusinessScope(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGBusinessScopeCreate
	if !hgDecode(w, r, &req) {
		return
	}
	item, err := h.service.HGCreateBusinessScope(r.Context(), actor, hgRequestID(r), req)
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, item)
}

// HGGetBusinessScope 以类型和业务 ID 查询编辑详情，不使用授权候选作为表单快照。
func (h *HGHandler) HGGetBusinessScope(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // 编辑详情可能包含调用者本人的业务用户 ID，不允许中间代理缓存。
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	item, err := h.service.HGGetBusinessScope(r.Context(), actor, query.Get("scopeType"), query.Get("scopeId"))
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, item)
}

// HGUpdateBusinessScope 同步更新业务实体与 IAM 显示名，不接受归属或状态变更。
func (h *HGHandler) HGUpdateBusinessScope(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGBusinessScopeUpdate
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGUpdateBusinessScope(r.Context(), actor, hgRequestID(r), req); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"updated": true})
}

// HGDisableBusinessScopeRequest 是按类型和不可变业务 ID 停用单项资源的协议；不接受客户端自报所有者或状态。
type HGDisableBusinessScopeRequest struct {
	ScopeType string `json:"scopeType"` // 六类可管理的权威业务类型。
	ScopeID   string `json:"scopeId"`   // 创建接口返回的 ID，不使用名称或区域代码。
}

// HGDisableBusinessScope 同事务停用业务实体和授权候选；已有绑定保留用于审计但不能继续执行业务权限。
func (h *HGHandler) HGDisableBusinessScope(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGDisableBusinessScopeRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGDisableBusinessScope(r.Context(), actor, hgRequestID(r), req.ScopeType, req.ScopeID); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"disabled": true})
}

// HGDeleteBusinessScopeRequest 是单条已停用业务资源的永久删除协议；不接受客户端提交资源状态或所有者。
type HGDeleteBusinessScopeRequest struct {
	ScopeType string `json:"scopeType"` // 六类可管理的权威业务类型。
	ScopeID   string `json:"scopeId"`   // 服务端签发的不可变业务 ID。
	Confirm   bool   `json:"confirm"`   // 必须显式为 true；缺省或 false 不执行永久删除。
}

// HGDeleteBusinessScope 先要求显式确认，再由服务层复核双权限、状态和引用。
func (h *HGHandler) HGDeleteBusinessScope(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGDeleteBusinessScopeRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if !req.Confirm {
		hgHTTPError(w, r, ErrHGInvalid)
		return
	}
	err := h.service.HGDeleteBusinessScope(r.Context(), actor, hgRequestID(r), req.ScopeType, req.ScopeID)
	if errors.Is(err, ErrHGConflict) {
		HGResponsePackage.HGFailStatus(w, r, http.StatusConflict, HGResponsePackage.HGErrorResult{
			Code: HGResponsePackage.Conflict.Code, Message: "资源未停用、仍被引用或状态已变化，不能永久删除",
		})
		return
	}
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"deleted": true})
}

// HGCreateScopeResource 以服务器生成的 ID 登记可授权候选；业务操作仍需另行接入实际资源鉴权。
func (h *HGHandler) HGCreateScopeResource(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGCreateScopeResourceRequest
	if !hgDecode(w, r, &req) {
		return
	}
	item, err := h.service.HGCreateScopeResource(r.Context(), actor, hgRequestID(r), req.ScopeType, req.Name)
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, item)
}

// HGListScopeResources 默认返回单类型的授权候选；view=management 切换为不参与实际授权的管理目录。
func (h *HGHandler) HGListScopeResources(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	limit, err := strconv.Atoi(query.Get("pageSize"))
	if query.Get("pageSize") != "" && err != nil {
		hgHTTPError(w, r, ErrHGInvalid)
		return
	}
	if query.Get("view") == "management" {
		w.Header().Set("Cache-Control", "no-store")
		items, next, more, err := h.service.HGListScopeManagement(r.Context(), actor, query.Get("scopeType"), query.Get("status"), query.Get("cursor"), limit)
		if err != nil {
			hgHTTPError(w, r, err)
			return
		}
		HGResponsePackage.SuccessResult(w, r, map[string]any{"list": items, "nextCursor": next, "hasMore": more})
		return
	}
	items, next, more, err := h.service.HGListScopeResources(r.Context(), actor, query.Get("scopeType"), query.Get("cursor"), limit)
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]any{"list": items, "nextCursor": next, "hasMore": more})
}

// HGScopeTypeRequest 是类型登记/编辑/停用协议；编码只在创建时可设，其他字段由服务端强制约束。
type HGScopeTypeRequest struct {
	Code        string `json:"code"`        // 唯一稳定编码。
	Name        string `json:"name"`        // 中文显示名称。
	Description string `json:"description"` // 业务用途。
	Status      *int   `json:"status"`      // 1 启用、0 停用；省略或 null 时创建默认 0，编辑保留原值，停用接口忽略。
}

// HGListScopeTypes 返回有界字典列表，包含尚未启用的设计类型。
func (h *HGHandler) HGListScopeTypes(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	cursor := uint64(0)
	if value := r.URL.Query().Get("cursor"); value != "" && value != "0" {
		var err error
		cursor, err = hgID(value)
		if err != nil {
			hgHTTPError(w, r, err)
			return
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	items, next, more, err := h.service.HGListScopeTypes(r.Context(), actor, cursor, limit)
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]any{"list": items, "nextCursor": next, "hasMore": more})
}

// HGGetScopeType 通过编码查询当前数据库状态供编辑页回填。
func (h *HGHandler) HGGetScopeType(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	item, err := h.service.HGGetScopeType(r.Context(), actor, r.URL.Query().Get("code"))
	if err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, item)
}

// HGCreateScopeType 创建类型及指定的字典状态；省略状态时默认停用。
func (h *HGHandler) HGCreateScopeType(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGScopeTypeRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGCreateScopeType(r.Context(), actor, hgRequestID(r), req.Code, req.Name, req.Description, req.Status); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"created": true})
}

// HGUpdateScopeType 更新名称、描述及可选状态；资源 ID 校验规则由服务端保持。
func (h *HGHandler) HGUpdateScopeType(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGScopeTypeRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGUpdateScopeType(r.Context(), actor, hgRequestID(r), req.Code, req.Name, req.Description, req.Status); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"updated": true})
}

// HGDisableScopeType 有历史绑定或是现有授权类型时拒绝停用。
func (h *HGHandler) HGDisableScopeType(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGScopeTypeRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGDisableScopeType(r.Context(), actor, hgRequestID(r), req.Code); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"disabled": true})
}

// HGGrantDirectBatch 一次 MFA 原子授权多个有界绑定；权限仅可收窄到角色现有权限子集，不接受自行扩张的作用域类型。
func (h *HGHandler) HGGrantDirectBatch(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgActor(w, r)
	if !ok {
		return
	}
	var req HGBatchGrantRequest
	if !hgDecode(w, r, &req) {
		return
	}
	if err := h.service.HGGrantDirectBatch(r.Context(), actor, hgRequestID(r), req); err != nil {
		hgHTTPError(w, r, err)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]bool{"granted": true})
}
