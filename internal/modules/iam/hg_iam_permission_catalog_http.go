package iam

import (
	PermissionCatalog "MLC_GO/internal/modules/iam/hg_permission_catalog"
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"
	HGPermissionPackage "MLC_GO/internal/pkg/permission"
	HGResponsePackage "MLC_GO/internal/response"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// IAM 权限目录读写共享请求预算；管理端搜索不会无期限占用数据库连接。
const hgCatalogTimeout = 2 * time.Second

// hgCatalogItem 是 IAM 权限目录列表和详情的 JSON 协议；不同于角色授权选择器。
type hgCatalogItem struct {
	ID          string `json:"id"`          // 目录主键，十进制字符串。
	Version     string `json:"version"`     // 目录版本，十进制字符串；更新和删除必须回传。
	Code        string `json:"code"`        // 稳定权限编码，创建后不能修改。
	Description string `json:"description"` // 权限用途说明，历史条目可为空。
	Example     string `json:"example"`     // 使用场景示例，空为未维护。
	Custom      bool   `json:"custom"`      // true 表示后台可管理的自定义项，否则只可维护说明。
	InUse       bool   `json:"inUse"`       // 自定义项有角色或绑定引用时为 true，不能删除。
}

// hgCatalogRequest 是 IAM 权限目录写入 JSON 协议；不接受角色 ID 或授权范围。
type hgCatalogRequest struct {
	ID          string `json:"id"`          // 更新/删除必填，创建时省略。
	Version     string `json:"version"`     // 更新/删除必填，创建时省略。
	Code        string `json:"code"`        // 创建必填，更新/删除省略。
	Description string `json:"description"` // 创建/更新必填，最多 255 个字符；删除省略。
	Example     string `json:"example"`     // 可空，最多 512 个字符；删除省略。
}

func hgCatalogResponse(hgItem PermissionCatalog.HGPermission) hgCatalogItem {
	return hgCatalogItem{
		ID: strconv.FormatUint(hgItem.ID, 10), Version: strconv.FormatUint(hgItem.Version, 10),
		Code: hgItem.Code, Description: hgItem.Description, Example: hgItem.Example, Custom: hgItem.Custom, InUse: hgItem.InUse,
	}
}

// HGListPermissionCatalog 按关键词和 ID 游标读取管理页数据，不改变角色选择器协议。
func (h *HGHandler) HGListPermissionCatalog(w http.ResponseWriter, r *http.Request) {
	hgActorID, hgOK := hgActor(w, r)
	if !hgOK {
		return
	}
	hgQuery, hgCursor, hgLimit := r.URL.Query(), uint64(0), 0
	if hgRaw := hgQuery.Get("cursor"); hgRaw != "" {
		hgValue, hgErr := strconv.ParseUint(hgRaw, 10, 64)
		if hgErr != nil {
			hgCatalogError(w, r, ErrHGInvalid)
			return
		}
		hgCursor = hgValue
	}
	if hgRaw := hgQuery.Get("pageSize"); hgRaw != "" {
		hgValue, hgErr := strconv.Atoi(hgRaw)
		if hgErr != nil || hgValue <= 0 {
			hgCatalogError(w, r, ErrHGInvalid)
			return
		}
		hgLimit = hgValue
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), hgCatalogTimeout)
	defer hgCancel()
	if hgErr := h.service.hgCanManage(hgCtx, hgActorID, false); hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	hgItems, hgMore, hgErr := PermissionCatalog.HGList(hgCtx, h.service.repo.db, hgQuery.Get("keyword"), hgCursor, hgLimit)
	if hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	hgList := make([]hgCatalogItem, 0, len(hgItems))
	for _, hgItem := range hgItems {
		hgList = append(hgList, hgCatalogResponse(hgItem))
	}
	hgNext := ""
	if hgMore {
		hgNext = hgList[len(hgList)-1].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	HGResponsePackage.SuccessResult(w, r, map[string]any{"list": hgList, "nextCursor": hgNext, "hasMore": hgMore})
}

// HGGetPermissionCatalogItem 按主键返回最新说明、示例和版本，供编辑页回填。
func (h *HGHandler) HGGetPermissionCatalogItem(w http.ResponseWriter, r *http.Request) {
	hgActorID, hgOK := hgActor(w, r)
	if !hgOK {
		return
	}
	hgIDValue, hgErr := hgID(r.URL.Query().Get("id"))
	if hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), hgCatalogTimeout)
	defer hgCancel()
	if hgErr = h.service.hgCanManage(hgCtx, hgActorID, false); hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	hgItem, hgErr := PermissionCatalog.HGDetail(hgCtx, h.service.repo.db, hgIDValue)
	if hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	HGResponsePackage.SuccessResult(w, r, hgCatalogResponse(hgItem))
}

// HGCreateCatalogPermission 新建自定义目录编码，不分配权限。
func (h *HGHandler) HGCreateCatalogPermission(w http.ResponseWriter, r *http.Request) {
	h.hgWriteCatalog(w, r, "iam.permission_catalog.create", PermissionCatalog.HGCreate)
}

// HGUpdateCatalogPermission 仅维护权限说明与示例。
func (h *HGHandler) HGUpdateCatalogPermission(w http.ResponseWriter, r *http.Request) {
	h.hgWriteCatalog(w, r, "iam.permission_catalog.update", PermissionCatalog.HGUpdate)
}

// HGDeleteCatalogPermission 仅移除未被引用的自定义条目。
func (h *HGHandler) HGDeleteCatalogPermission(w http.ResponseWriter, r *http.Request) {
	h.hgWriteCatalog(w, r, "iam.permission_catalog.delete", PermissionCatalog.HGDelete)
}

func (h *HGHandler) hgWriteCatalog(w http.ResponseWriter, r *http.Request, hgAction string,
	hgMutate func(context.Context, *sql.Tx, PermissionCatalog.HGMutation) (PermissionCatalog.HGPermission, error)) {
	hgActorID, hgOK := hgActor(w, r)
	if !hgOK {
		return
	}
	var hgRequest hgCatalogRequest
	if !hgDecode(w, r, &hgRequest) {
		return
	}
	hgCommand := PermissionCatalog.HGMutation{Code: hgRequest.Code, Description: hgRequest.Description, Example: hgRequest.Example}
	var hgErr error
	if hgRequest.ID != "" {
		hgCommand.ID, hgErr = hgID(hgRequest.ID)
		if hgErr != nil {
			hgCatalogError(w, r, hgErr)
			return
		}
	}
	if hgRequest.Version != "" {
		hgCommand.Version, hgErr = hgID(hgRequest.Version)
		if hgErr != nil {
			hgCatalogError(w, r, hgErr)
			return
		}
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), hgCatalogTimeout)
	defer hgCancel()
	hgItem, hgErr := h.service.hgMutateCatalog(hgCtx, hgActorID, hgRequestID(r), hgAction, hgCommand, hgMutate)
	if hgErr != nil {
		hgCatalogError(w, r, hgErr)
		return
	}
	HGResponsePackage.SuccessResult(w, r, map[string]string{"id": strconv.FormatUint(hgItem.ID, 10)})
}

func (s *HGService) hgMutateCatalog(hgCtx context.Context, hgActorID, hgRequest, hgAction string, hgCommand PermissionCatalog.HGMutation,
	hgMutate func(context.Context, *sql.Tx, PermissionCatalog.HGMutation) (PermissionCatalog.HGPermission, error)) (PermissionCatalog.HGPermission, error) {
	if s == nil || s.repo == nil || !hgValidText(hgActorID, 64) {
		return PermissionCatalog.HGPermission{}, ErrHGForbidden
	}
	hgTx, hgErr := s.repo.db.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return PermissionCatalog.HGPermission{}, hgErr
	}
	defer hgTx.Rollback()
	if hgErr = hgApprovalActorTx(hgCtx, hgTx, hgActorID, string(HGPermissionPackage.HGIAMRoleGrant)); hgErr != nil {
		return PermissionCatalog.HGPermission{}, hgErr
	}
	// 目录维护不是普通角色授权；必须有有效全局超管绑定，锁定资格直至目录写入提交。
	var hgOne int
	hgErr = hgTx.QueryRowContext(hgCtx, SQLQueriesPackage.HGSelectIAMGlobalSuperAdminForApproval, hgActorID).Scan(&hgOne)
	if errors.Is(hgErr, sql.ErrNoRows) {
		return PermissionCatalog.HGPermission{}, ErrHGForbidden
	}
	if hgErr != nil {
		return PermissionCatalog.HGPermission{}, hgErr
	}
	hgItem, hgErr := hgMutate(hgCtx, hgTx, hgCommand)
	if hgErr != nil {
		return PermissionCatalog.HGPermission{}, hgErr
	}
	// 不记录可自由输入的正文，也不推进授权修订：没有角色或绑定发生变化。
	if hgErr = hgAudit(hgCtx, hgTx, hgActorID, hgAction, "permission", strconv.FormatUint(hgItem.ID, 10), hgRequest,
		map[string]any{"code": hgItem.Code, "version": hgItem.Version}); hgErr != nil {
		return PermissionCatalog.HGPermission{}, hgErr
	}
	return hgItem, hgTx.Commit()
}

func hgCatalogError(w http.ResponseWriter, r *http.Request, hgErr error) {
	hgStatus, hgCode, hgMessage := http.StatusServiceUnavailable, HGResponsePackage.InternalError.Code, "权限目录暂不可用，请稍后重试"
	switch {
	case errors.Is(hgErr, ErrHGInvalid), errors.Is(hgErr, PermissionCatalog.ErrHGInvalid):
		hgStatus, hgCode, hgMessage = http.StatusBadRequest, HGResponsePackage.InvalidParam.Code, "权限目录参数无效，请检查编码及字段长度"
	case errors.Is(hgErr, ErrHGForbidden):
		hgStatus, hgCode, hgMessage = http.StatusForbidden, HGResponsePackage.Forbidden.Code, "没有访问或维护权限目录的权限"
	case errors.Is(hgErr, PermissionCatalog.ErrHGNotFound):
		hgStatus, hgCode, hgMessage = http.StatusNotFound, HGResponsePackage.InvalidParam.Code, PermissionCatalog.ErrHGNotFound.Error()
	default:
		// 只公开已登记的冲突文案，底层数据库消息不得进入响应。
		for _, hgConflict := range [...]error{PermissionCatalog.ErrHGDuplicate, PermissionCatalog.ErrHGStale,
			PermissionCatalog.ErrHGInUse, PermissionCatalog.ErrHGProtected, PermissionCatalog.ErrHGCapacity} {
			if errors.Is(hgErr, hgConflict) {
				hgStatus, hgCode, hgMessage = http.StatusConflict, HGResponsePackage.Conflict.Code, hgConflict.Error()
				break
			}
		}
	}
	HGResponsePackage.HGFailStatus(w, r, hgStatus, HGResponsePackage.HGErrorResult{Code: hgCode, Message: hgMessage})
}
