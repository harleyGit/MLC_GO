package HGRouterPackage

import (
	"MLC_GO/internal/modules/commerce"
	user "MLC_GO/internal/modules/user/middleware"
	config "MLC_GO/internal/pkg/config"
	permission "MLC_GO/internal/pkg/permission"
	"net/http"
)

// HGCommerceBasePath 与旧 M币商城及 debug CNY 沙箱隔离；正式结算只在已加载的 pre/prod 注册。
const HGCommerceBasePath = "/api/v1/commerce"

// HGNewCommerceRouteGroup 复用 JWT、API Guard、签名及商城 IAM 权限校验。
func HGNewCommerceRouteGroup(h *commerce.HGHandler, authorizer HGRouteAuthorizer) http.Handler {
	group := NewRouteGroup(RouteGroupConfig{BasePath: HGCommerceBasePath, AuthMiddleware: user.AuthMiddleware, Authorizer: authorizer}, hgCommerceRoutes(h))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		group.ServeHTTP(w, r)
	})
}

// HGCommerceRouteCatalog 返回与实际注册一致的生产商品路径及权限声明。
func HGCommerceRouteCatalog() []RouteCatalogItem {
	return BuildRouteCatalogItems(hgCommerceRoutes(nil))
}

func hgCommerceRoutes(h *commerce.HGHandler) []RouteSpec {
	var categories, publicCategories, adminCategories, createCategory, editCategory, deleteCategory, categoryImage, categoryUnused, categoryRemove, create, edit, submit, review, publish, unpublish, archive, list, mine, pending, detail, mineDetail, pendingDetail, image, unused, remove http.HandlerFunc
	var inventory, adjust, preview, createOrder, orderDetail, orders, cancelOrder, payment, refund, callback, settle, reconcile, merchantOrders, merchantDetail, shipment http.HandlerFunc
	var template, adminTemplate, saveTemplate, publishTemplate, shopCategoryPolicy http.HandlerFunc
	var validateTemplate, templateHistory http.HandlerFunc
	var offers, batchOffers, skuOptions, specFilters, banProduct http.HandlerFunc
	var cart, setCart, plans, savePlan, myMemberships http.HandlerFunc
	var composeWorkspace, editWorkspace, validateCreate, validateEdit http.HandlerFunc
	if h != nil {
		categories, createCategory = h.HGCategories, h.HGCreateCategory
		adminCategories = h.HGAdminCategories
		publicCategories = h.HGPublicCategories
		template, adminTemplate, saveTemplate, publishTemplate = h.HGCategoryTemplate, h.HGAdminTemplateGET, h.HGAdminTemplateSave, h.HGAdminTemplatePublish
		validateTemplate, templateHistory = h.HGAdminTemplateValidate, h.HGAdminTemplateHistory
		shopCategoryPolicy = h.HGAdminShopCategoryPolicy
		offers, batchOffers = h.HGOffers, h.HGBatchOffers
		skuOptions = h.HGSKUOptions
		specFilters = h.HGProductSpecFilters
		banProduct = h.HGBanProduct
		cart, setCart, plans, savePlan, myMemberships = h.HGCart, h.HGSetCart, h.HGMerchantPlans, h.HGSaveMerchantPlan, h.HGMyMemberships
		composeWorkspace, editWorkspace = h.HGComposeWorkspace, h.HGEditWorkspace
		validateCreate, validateEdit = h.HGValidateNewPublish, h.HGValidateEditPublish
		editCategory = h.HGEditCategory
		deleteCategory = h.HGDeleteCategory
		categoryImage = h.HGUploadCategoryImage
		categoryUnused, categoryRemove = h.HGUnusedCategoryImages, h.HGDeleteUnusedCategoryImage
		create, edit, submit, review, publish, unpublish = h.HGCreateDraft, h.HGEditDraft, h.HGSubmit, h.HGReview, h.HGPublish, h.HGUnpublish
		archive = h.HGArchive
		list, mine, pending, detail, mineDetail, pendingDetail = h.HGList, h.HGMine, h.HGPending, h.HGDetail, h.HGMineDetail, h.HGPendingDetail
		image, unused, remove = h.HGImage, h.HGUnusedImages, h.HGDeleteUnusedImage
		inventory, adjust, preview, createOrder = h.HGInventory, h.HGInventoryAdjust, h.HGOrderPreview, h.HGOrderCreate
		orderDetail, orders, cancelOrder, payment, shipment = h.HGOrderDetail, h.HGOrderList, h.HGOrderCancel, h.HGOrderPayment, h.HGOrderShipment
		refund, callback, merchantOrders, merchantDetail = h.HGOrderRefund, h.HGSimulatedCallback, h.HGMerchantOrders, h.HGMerchantOrderDetail
		reconcile = h.HGSimulatedReconcile
		settle = h.HGSimulatedSettle
	}
	routes := []RouteSpec{
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/categories", true, "本人可经营普通类目", categories),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/categories", true, "普通类目只读下钻及店铺可发布类目", publicCategories),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/categories/template", true, "店铺读取已发布的类目模板", template),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/categories", true, "平台普通父子类目", adminCategories, permission.HGMallMerchantReview, permission.HGMallTemplateRead).HGWithAnyPermission(),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories", true, "平台维护类目", createCategory, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/edit", true, "平台编辑普通类目", editCategory, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/delete", true, "平台停用类目", deleteCategory, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/merchant/categories", true, "平台读取店铺经营类目", shopCategoryPolicy, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/merchant/categories", true, "平台配置店铺经营类目", shopCategoryPolicy, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/categories/template", true, "平台读取最新类目模板版本", adminTemplate, permission.HGMallTemplateRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/template", true, "平台保存类目模板草稿", saveTemplate, permission.HGMallTemplateUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/template/publish", true, "平台发布类目模板", publishTemplate, permission.HGMallTemplatePublish),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/template/validate", true, "平台验证并预览类目模板编译", validateTemplate, permission.HGMallTemplateValidate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/categories/template/history", true, "平台类目模板历史版本", templateHistory, permission.HGMallTemplateRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/images", true, "管理员上传类目图片", categoryImage, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/categories/images/unused", true, "本人未绑定类目图片", categoryUnused, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/categories/images/delete", true, "清理本人未绑定类目图片", categoryRemove, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products", true, "创建 CNY 商品草稿", create, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/edit", true, "本人编辑草稿版本", edit, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/products/compose", true, "读取本人新商品工作稿", composeWorkspace, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodPut, HGCommerceBasePath, "/merchant/products/compose", true, "保存本人新商品工作稿", composeWorkspace, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/products/workspace", true, "读取本人商品编辑工作稿", editWorkspace, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPut, HGCommerceBasePath, "/merchant/products/workspace", true, "按修订号保存商品编辑工作稿", editWorkspace, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/compose/validate", true, "只读预检新商品工作稿", validateCreate, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/workspace/validate", true, "只读预检本人商品编辑工作稿", validateEdit, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/submit", true, "商品提交审核", submit, permission.HGMallProductPublish),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/products/decision", true, "商品审批", review, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/products/ban", true, "封禁商品并保留历史订单", banProduct, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/publish", true, "本人商品上架", publish, permission.HGMallProductPublish),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/unpublish", true, "本人商品下架", unpublish, permission.HGMallProductPublish),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/archive", true, "本人商品永久归档", archive, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/products", true, "生产 CNY 已上架目录", list),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/products/detail", true, "生产 CNY 商品公开详情", detail),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/products/sku-options", true, "已上架商品的快捷规格与可售状态", skuOptions),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/products/spec-filters", true, "公开叶子类目的同 SKU 组合筛选项", specFilters),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/products", true, "本人商品游标列表", mine),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/products/detail", true, "本人草稿详情", mineDetail),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/products/offers", true, "本店已审核 SKU 价格和库存", offers, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/products/offers", true, "本店批量改价、库存盘点及停售 SKU", batchOffers, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/membership-plans", true, "本店会员方案列表", plans),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/membership-plans", true, "本店会员方案版本", savePlan, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/cart/items", true, "本人购物车", cart),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/cart/items", true, "设置本人购物车规格与数量", setCart),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/membership/me", true, "本人隔离模拟会员权益", myMemberships),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/products/pending", true, "待审商品游标列表", pending, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/products/detail", true, "待审商品审核详情", pendingDetail, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/images", true, "本人上传生产商品图片", image, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/images/unused", true, "本人未绑定图片", unused),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/images/delete", true, "清理本人未绑定图片", remove, permission.HGMallProductCreate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/inventory", true, "本店 debug SKU 库存", inventory, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/inventory/adjust", true, "本店 debug 有审计的库存盘点", adjust, permission.HGMallProductUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/orders/preview", true, "debug 服务端报价", preview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/orders", true, "debug 待支付订单与库存预占", createOrder),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/orders/detail", true, "本人生产 CNY 订单详情", orderDetail),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/orders", true, "本人生产 CNY 订单列表", orders),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/orders/cancel", true, "本人待支付订单取消", cancelOrder),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/orders/payment", true, "debug 模拟支付尝试", payment),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/orders/refund", true, "debug 模拟已付未发货退款", refund),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/simulated-payment/callback", true, "隔离 debug 已验签模拟渠道回调", callback, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/simulated-payment/settle", true, "隔离 debug 管理员生成一次模拟收款事件", settle, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/simulated-payment/reconcile", true, "隔离 debug 模拟订单对账漂移报告", reconcile, permission.HGMallMerchantReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/orders", true, "本店已付订单列表", merchantOrders, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/merchant/orders/detail", true, "本店已付订单详情", merchantDetail, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/merchant/orders/ship", true, "本人已付可履约订单发货", shipment, permission.HGMallOrderShip),
	}
	if config.IsCommerceFormalEnvironment() {
		routes = append(routes, hgCommerceFormalRoutes(h)...)
	}
	routes = append(routes, hgCommerceSimulationRoutes(h)...)
	return append(routes, hgCommerceAttributeRoutes(h)...)
}

func hgCommerceAttributeRoutes(h *commerce.HGHandler) []RouteSpec {
	var list, detail, groups, create, edit, disable http.HandlerFunc
	if h != nil {
		list, detail, groups = h.HGAttributeList, h.HGAttributeDetail, h.HGAttributeGroupList
		create, edit, disable = h.HGAttributeCreate, h.HGAttributeEdit, h.HGAttributeDelete
	}
	return []RouteSpec{
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/attributes", true, "公共商品属性游标列表", list, permission.HGMallAttributeRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/attributes/detail", true, "公共商品属性与标准值详情", detail, permission.HGMallAttributeRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/admin/attributes/groups", true, "公共商品属性分组", groups, permission.HGMallAttributeRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/attributes", true, "创建公共商品属性和标准值", create, permission.HGMallAttributeCreate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/attributes/edit", true, "更新公共商品属性和标准值", edit, permission.HGMallAttributeUpdate),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/admin/attributes/delete", true, "停用公共商品属性", disable, permission.HGMallAttributeUpdate),
	}
}

func hgCommerceFormalRoutes(h *commerce.HGHandler) []RouteSpec {
	var capabilities, preview, create, orders, detail, groups, start, refresh, cancel, refund http.HandlerFunc
	if h != nil {
		capabilities, preview, create, orders = h.HGCheckoutCapabilities, h.HGCheckoutPreview, h.HGCheckoutCreate, h.HGCheckoutOrders
		detail, groups, start, refresh = h.HGCheckoutDetail, h.HGCheckoutGroups, h.HGCheckoutStart, h.HGCheckoutRefresh
		cancel, refund = h.HGCheckoutCancel, h.HGCheckoutRefund
	}
	return []RouteSpec{
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/checkout/capabilities", true, "正式人民币可用渠道能力", capabilities),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/preview", true, "正式单买或拼单报价", preview),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/orders", true, "本人正式订单与权威 M 币抵扣", create),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/checkout/orders", true, "本人正式订单游标页", orders),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/checkout/orders/detail", true, "本人正式订单与拼单进度", detail),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/checkout/groups", true, "当前 SKU 可参与的正式拼单", groups),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/orders/payment", true, "发起本人订单的正式支付", start),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/orders/refresh", true, "服务端对账正式订单", refresh),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/orders/cancel", true, "关闭本人正式待付订单", cancel),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/checkout/orders/refund", true, "本人正式订单原路全额退款", refund),
	}
}
