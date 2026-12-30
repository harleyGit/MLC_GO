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
	var plans, subscription, records, orders, quote, create http.HandlerFunc
	if h != nil {
		plans, subscription, records = h.HGSubscriptionRoutes("plans"), h.HGSubscriptionRoutes("subscription"), h.HGSubscriptionRoutes("records")
		orders, quote, create = h.HGSubscriptionRoutes("orders"), h.HGSubscriptionRoutes("quote"), h.HGSubscriptionRoutes("create")
		levels, profile, checkIn, experience, tasks = h.HGLevels, h.HGProfile, h.HGCheckIn, h.HGExperience, h.HGTasks
	}
	return []RouteSpec{
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/plans", true, "查询平台会员套餐", plans),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/subscription", true, "查询本人付费会员状态", subscription),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/subscription/records", true, "查询本人会员开通记录", records),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/purchase/orders", true, "查询本人会员订单和履约状态", orders),
		NewRouteSpec("membership", http.MethodPost, HGMembershipModuleBasePath, "/purchase/quote", true, "获取会员卡报价", quote),
		NewRouteSpec("membership", http.MethodPost, HGMembershipModuleBasePath, "/purchase/orders", true, "创建会员卡订单", create),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/levels", true, "查询生效成长等级门槛", levels),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/profile", true, "查询本人会员成长等级", profile),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/tasks", true, "查询本人已接入的成长任务状态", tasks),
		NewRouteSpec("membership", http.MethodPost, HGMembershipModuleBasePath, "/me/checkin", true, "本人成长签到", checkIn),
		NewRouteSpec("membership", http.MethodGet, HGMembershipModuleBasePath, "/me/experience/ledgers", true, "按游标查询本人成长流水", experience),
	}
}
