package HGRouterPackage

import (
	"net/http"

	"MLC_GO/internal/modules/membership/handler"
	hguser "MLC_GO/internal/modules/user/middleware"
)

const HGMembershipModuleBasePath = "/api/v1/membership" // 本人会员 API 基础路径。

// HGNewMembershipRouteGroup 以同一声明生成 JWT、签名守卫和业务路由。
func HGNewMembershipRouteGroup(h *handler.HGHandler) http.Handler {
	return NewRouteGroup(RouteGroupConfig{BasePath: HGMembershipModuleBasePath, AuthMiddleware: hguser.AuthMiddleware}, hgMembershipRoutes(h))
}

// HGMembershipRouteCatalog 返回已实现会员路由的目录定义。
func HGMembershipRouteCatalog() []RouteCatalogItem {
	return BuildRouteCatalogItems(hgMembershipRoutes(nil))
}

func hgMembershipRoutes(h *handler.HGHandler) []RouteSpec {
	var levels, profile, checkIn, experience, tasks http.HandlerFunc
	if h != nil {
		levels, profile, checkIn, experience, tasks = h.HGLevels, h.HGProfile, h.HGCheckIn, h.HGExperience, h.HGTasks
	}
	return []RouteSpec{
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/levels", true, "查询生效成长等级门槛", levels),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/profile", true, "查询本人会员成长等级", profile),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/tasks", true, "查询本人已接入的成长任务状态", tasks),
		NewRouteSpec("membership", http.MethodPost, HGMembershipModuleBasePath, "/me/checkin", true, "本人成长签到", checkIn),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/experience/ledgers", true, "按游标查询本人成长流水", experience),
	}
}
