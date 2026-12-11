package module

import (
	HGHandlerPackage "MLC_GO/internal/handler"
	IAMPackage "MLC_GO/internal/modules/iam"
	UserJWTMiddlewarePackage "MLC_GO/internal/modules/user/middleware"
	HGRouterPackage "MLC_GO/internal/pkg/hg_router"
	PersistenceSQLPackage "MLC_GO/internal/pkg/mysql"
	HGPermissionPackage "MLC_GO/internal/pkg/permission"
	PersistenceRedisPackage "MLC_GO/internal/pkg/redis"
	"net/http"
)

const hgBasePath = "/api/v1/iam"

// HGModule 将 IAM 接口注册到根路由，复用 JWT 和 API Guard。
type HGModule struct {
	handler      *IAMPackage.HGHandler             // 模块私有 HTTP 处理器。
	hgAuthorizer HGRouterPackage.HGRouteAuthorizer // IAM 活动管理员及全局权限校验。
}

// RegisterHGModule 注入共享 SQL 连接并注册 IAM 模块。
func RegisterHGModule(sqlManager *PersistenceSQLPackage.HGSQLManager, caches ...*PersistenceRedisPackage.RedisService) *IAMPackage.HGService {
	repo := IAMPackage.NewHGRepository(sqlManager.GetSQLDB())
	if len(caches) > 0 {
		repo.WithHGPermissionCache(caches[0])
	}
	hgService := IAMPackage.NewHGService(repo)
	HGHandlerPackage.RegisterModule(&HGModule{handler: IAMPackage.NewHGHandler(hgService), hgAuthorizer: IAMPackage.NewHGAssetAuthorizer(hgService)})
	return hgService
}

// Name 返回模块注册名。
func (m *HGModule) Name() string { return "iam" }

// BasePath 返回 IAM API 前缀。
func (m *HGModule) BasePath() string { return hgBasePath }

// Handler 返回带 JWT 和 API Guard 的路由组。
func (m *HGModule) Handler() http.Handler {
	return HGRouterPackage.NewRouteGroup(HGRouterPackage.RouteGroupConfig{BasePath: hgBasePath, Authorizer: m.hgAuthorizer, AuthMiddleware: UserJWTMiddlewarePackage.AuthMiddleware}, hgRoutes(m.handler))
}

// RouteCatalog 返回 IAM 路由清单。
func RouteCatalog() []HGRouterPackage.RouteCatalogItem {
	return HGRouterPackage.BuildRouteCatalogItems(hgRoutes(nil))
}

func hgRoutes(handler *IAMPackage.HGHandler) []HGRouterPackage.RouteSpec {
	var meAccess, authorizeAccess, realtimeToken, logoutRealtime http.HandlerFunc
	var list, create, update, disable, bindings, pendingGrants, grant, directGrant, revoke, permissions, setPermissions, mfaEnroll, mfaConfirm, approvals, approve, reject http.HandlerFunc
	var catalogList, catalogDetail, catalogCreate, catalogUpdate, catalogDelete http.HandlerFunc // 独立维护目录，不改变角色勾选权限的接口。
	var scopeList, scopeResources, scopeResourceCreate, businessScopeCreate, businessScopeDisable, scopeGet, scopeCreate, scopeUpdate, scopeDisable, batchGrant http.HandlerFunc
	var businessScopeDetail, businessScopeUpdate, businessScopeDelete http.HandlerFunc // 业务资源详情及写操作，复用既有双权限。
	var ownMFAEnroll, ownMFAConfirm, recoveryStatus, recoverySendBind, recoverySendReset, recoveryBind, recoveryReset http.HandlerFunc
	if handler != nil {
		ownMFAEnroll, ownMFAConfirm = handler.HGOwnMFAEnroll, handler.HGOwnMFAConfirm
		recoveryStatus, recoverySendBind, recoverySendReset = handler.HGOwnRecoveryStatus, handler.HGOwnRecoverySendBindCode, handler.HGOwnRecoverySendResetCode
		recoveryBind, recoveryReset = handler.HGOwnRecoveryBind, handler.HGOwnRecoveryReset
		meAccess, authorizeAccess = handler.HGMeAccess, handler.HGAuthorizeAccess
		realtimeToken = handler.HGRealtimeToken
		logoutRealtime = handler.HGLogoutRealtime
		batchGrant = handler.HGGrantDirectBatch
		scopeList, scopeGet, scopeCreate, scopeUpdate, scopeDisable = handler.HGListScopeTypes, handler.HGGetScopeType, handler.HGCreateScopeType, handler.HGUpdateScopeType, handler.HGDisableScopeType
		scopeResources = handler.HGListScopeResources
		scopeResourceCreate = handler.HGCreateScopeResource
		businessScopeCreate = handler.HGCreateBusinessScope
		businessScopeDisable = handler.HGDisableBusinessScope
		businessScopeDelete = handler.HGDeleteBusinessScope
		businessScopeDetail, businessScopeUpdate = handler.HGGetBusinessScope, handler.HGUpdateBusinessScope
		list, create, update, disable = handler.HGListRoles, handler.HGCreateRole, handler.HGUpdateRole, handler.HGDisableRole
		bindings, pendingGrants, grant, revoke = handler.HGListBindings, handler.HGListPendingGrants, handler.HGGrant, handler.HGRevoke
		directGrant = handler.HGGrantDirect
		permissions, setPermissions = handler.HGListPermissions, handler.HGSetRolePermissions
		catalogList, catalogDetail = handler.HGListPermissionCatalog, handler.HGGetPermissionCatalogItem
		catalogCreate, catalogUpdate, catalogDelete = handler.HGCreateCatalogPermission, handler.HGUpdateCatalogPermission, handler.HGDeleteCatalogPermission
		mfaEnroll, mfaConfirm = handler.HGEnrollMFA, handler.HGConfirmMFA
		approvals, approve, reject = handler.HGListApprovals, handler.HGApproveApproval, handler.HGRejectApproval
	}
	// 管理端权限是带字符串值的 HGPermission 枚举：HGIAMRoleRead="iam:role:read"，
	// HGIAMRoleGrant="iam:role:grant"，HGIAMRoleGrantDirect="iam:role:grant_direct"，HGIAMApprovalApprove="iam:approval:approve"。
	// 除 JWT 外，授权器还要求当前 user_id 为活动管理员，且有未过期的全局角色绑定及对应权限。
	return []HGRouterPackage.RouteSpec{
		// 本人 MFA 安全设置只由 JWT 主体决定，不要求 IAM 角色；管理员原路由权限保持不变。
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/enroll", true, "本人登记 MFA", ownMFAEnroll),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/confirm", true, "本人启用 MFA", ownMFAConfirm),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/me/mfa/recovery", true, "本人恢复邮箱状态", recoveryStatus),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/recovery/send-bind", true, "发送新恢复邮箱验证码", recoverySendBind),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/recovery/bind", true, "验证并绑定恢复邮箱", recoveryBind),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/recovery/send-reset", true, "向已验证邮箱发送找回码", recoverySendReset),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/mfa/recovery/reset", true, "找回 MFA 并撤销所有旧会话", recoveryReset),
		// 本人权限快照与全局权限预判仅要求 JWT；具体业务资源仍由业务 API 独立鉴权。
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/me/access", true, "获取本人授权快照", meAccess),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/me/sync", true, "实时重连同步本人授权快照", meAccess),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/me/realtime", true, "签发本人 IAM 实时频道凭据", realtimeToken),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/me/logout", true, "撤销当前登录会话并断开本人实时频道", logoutRealtime),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/authorize", true, "全局权限预判", authorizeAccess),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/scope-types/list", true, "查询作用域类型", scopeList, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/scope-resources/list", true, "查询授权候选或作用域资源管理目录", scopeResources, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/scope-resources", true, "登记 IAM 作用域候选资源", scopeResourceCreate, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/business-scopes", true, "建立权威业务实体及同 ID 的 IAM 资源", businessScopeCreate, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/business-scopes/detail", true, "查询作用域业务实体的编辑详情", businessScopeDetail, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/business-scopes/update", true, "更新业务实体及 IAM 资源显示名称", businessScopeUpdate, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/business-scopes/disable", true, "停用权威业务实体及授权候选", businessScopeDisable, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/business-scopes/delete", true, "永久删除未被引用的已停用业务资源", businessScopeDelete, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/scope-types/detail", true, "查询作用域类型详情", scopeGet, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/scope-types", true, "创建作用域类型", scopeCreate, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/scope-types/update", true, "更新作用域类型", scopeUpdate, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/scope-types/disable", true, "停用作用域类型", scopeDisable, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/roles/list", true, "查询角色", list, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/roles", true, "创建角色", create, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/roles/update", true, "更新角色", update, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/roles/disable", true, "停用角色", disable, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/bindings/list", true, "查询员工角色", bindings, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/bindings/pending", true, "查询目标员工待审批角色", pendingGrants, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/bindings/grant", true, "授予员工角色", grant, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/bindings/grant-direct", true, "直接授予员工角色", directGrant, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/bindings/grant-direct-batch", true, "批量直接授予员工角色", batchGrant, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMRoleGrantDirect),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/bindings/revoke", true, "撤销员工角色", revoke, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/permissions/list", true, "查询权限目录", permissions, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/permissions/catalog/list", true, "搜索 IAM 权限目录", catalogList, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/permissions/catalog/detail", true, "查询权限目录详情", catalogDetail, HGPermissionPackage.HGIAMRoleRead),
		// 写接口在服务事务中再验证有效全局超管绑定；不因持有普通角色授权权限而开放。
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/permissions/catalog", true, "新建自定义权限", catalogCreate, HGPermissionPackage.HGIAMRoleRead, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/permissions/catalog/update", true, "更新权限说明及示例", catalogUpdate, HGPermissionPackage.HGIAMRoleRead, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/permissions/catalog/delete", true, "删除未被引用的自定义权限", catalogDelete, HGPermissionPackage.HGIAMRoleRead, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/roles/permissions", true, "设置角色权限", setPermissions, HGPermissionPackage.HGIAMRoleGrant),
		// /mfa/enroll 仅为当前管理员绑定自己的 TOTP，不授予 IAM 权限：还要复核本人登录密码、检查 Redis 尝试次数和 MFA 加密密钥。
		// /mfa/confirm 使用绑定时返回的密钥生成的六位动态码启用因子；两者均要求 HGIAMRoleGrant，不接受代他人绑定。
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/mfa/enroll", true, "绑定 TOTP 因子", mfaEnroll, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/mfa/confirm", true, "启用 TOTP 因子", mfaConfirm, HGPermissionPackage.HGIAMRoleGrant),
		HGRouterPackage.NewRouteSpec("iam", http.MethodGet, hgBasePath, "/approvals/list", true, "查询待审批授权", approvals, HGPermissionPackage.HGIAMRoleRead),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/approvals/approve", true, "批准授权", approve, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMApprovalApprove),
		HGRouterPackage.NewRouteSpec("iam", http.MethodPost, hgBasePath, "/approvals/reject", true, "拒绝授权", reject, HGPermissionPackage.HGIAMRoleGrant, HGPermissionPackage.HGIAMApprovalApprove),
	}
}
