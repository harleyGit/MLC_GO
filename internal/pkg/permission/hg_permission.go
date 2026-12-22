// Package permission 集中定义 IAM 权限协议；权限枚举只描述能力，不授予任何用户或角色。
package permission

import "slices"

// HGPermission 是路由可声明的 IAM 权限枚举，字符串值与版本化迁移及 JSON 协议保持一致。
// 谁拥有权限由 MySQL IAM 表及受控授权流程决定，不能根据枚举存在与否直接放行。
type HGPermission string

const (
	// IAM 管理端权限均要求 JWT 对应的 user_id 是 admin_user 中的活动管理员，
	// 且持有未撤销、未过期的全局 IAM 角色绑定；权限码存在不等于已获授权。
	// HGIAMRoleRead = "iam:role:read"：可查看角色、绑定、权限目录及待审批列表，不可申请授权。
	HGIAMRoleRead HGPermission = "iam:role:read" // 读取角色、绑定、权限目录和待审批列表；不允许变更授权。
	// HGIAMRoleGrant = "iam:role:grant"：角色管理、授权申请及本人 MFA 绑定入口。
	// 绑定 MFA 仍须复核当前登录密码、通过 Redis 限流且服务端配置加密密钥；授权申请还需 MFA 与双人审批。
	HGIAMRoleGrant HGPermission = "iam:role:grant" // 管理角色及发起授权变更；扩权仍须 MFA、双人审批与可委派权限校验。
	// HGIAMRoleGrantDirect 单独控制无需第二人审批的授权；仅受控角色持有，仍需本人 MFA、禁止自授并检查可委派权限。
	HGIAMRoleGrantDirect HGPermission = "iam:role:grant_direct" // 即时授予非超级管理员角色；不会替代普通授权申请。
	// HGIAMApprovalApprove = "iam:approval:approve"：审批或拒绝他人申请时还必须同时拥有 HGIAMRoleGrant；不可自批。
	HGIAMApprovalApprove          HGPermission = "iam:approval:approve"          // 裁决 IAM 扩权申请；需同时拥有角色管理权，且不能审批本人申请。
	HGVideoSubmissionRead         HGPermission = "video:submission:read"         // 读取视频投稿；资源可见范围仍由业务层限制。
	HGVideoSubmissionCreate       HGPermission = "video:submission:create"       // 创建本人视频投稿；首次创作者身份由现有业务流程建立。
	HGVideoSubmissionUpdate       HGPermission = "video:submission:update"       // 修改本人草稿或允许编辑的投稿；继续校验归属和稿件状态。
	HGMallProductCreate           HGPermission = "mall:product:create"           // 创建商品草稿；要求商家审核通过并校验商品归属。
	HGMallProductUpdate           HGPermission = "mall:product:update"           // 编辑、归档或补充本人商品；继续执行业务状态及审核流程。
	HGMallProductPublish          HGPermission = "mall:product:publish"          // 商品发布能力；枚举声明不替代业务审核与上架条件。
	HGMallMerchantReview          HGPermission = "mall:merchant:review"          // 现有商城统一审核入口权限，覆盖商家、商品、补图和编辑审核。
	HGMallProductReview           HGPermission = "mall:product:review"           // 独立商品审核权限码；当前统一审核入口仍使用 HGMallMerchantReview。
	HGMallAttributeRead           HGPermission = "mall:attribute:read"           // 活动管理员读取公共商品属性和标准值。
	HGMallAttributeCreate         HGPermission = "mall:attribute:create"         // 创建公共属性及同事务标准值，不授予商家权限。
	HGMallAttributeUpdate         HGPermission = "mall:attribute:update"         // 更新、停用定义或标准值；不修改已发布模板。
	HGMallTemplateRead            HGPermission = "mall:template:read"            // 查看当前类目模板与版本历史。
	HGMallTemplateUpdate          HGPermission = "mall:template:update"          // 新建或编辑草稿，不授予发布能力。
	HGMallTemplateValidate        HGPermission = "mall:template:validate"        // 只读编译商家表单。
	HGMallTemplatePublish         HGPermission = "mall:template:publish"         // 发布已保存并重新校验的指定修订。
	HGMallTemplateRestore         HGPermission = "mall:template:restore"         // 与草稿编辑权限一起复制历史规则为新草稿。
	HGMallOrderRead               HGPermission = "mall:order:read"               // 读取本人店铺订单；不能跨店读取订单或买家隐私。
	HGMallOrderShip               HGPermission = "mall:order:ship"               // 为本人店铺订单填写物流并发货；要求订单状态允许发货。
	HGSimTradeAfterSaleReview     HGPermission = "mall:after_sale:review"        // 处理有效店铺作用域内的售后，不授予调账能力。
	HGSimTradeOpsRead             HGPermission = "mall:sim_trade:read"           // 运营只读模拟订单对账和异常。
	HGSimTradeCarrierWrite        HGPermission = "mall:sim_logistics:write"      // 隔离承运商模拟身份仅登记模拟轨迹。
	HGSimBankRead                 HGPermission = "mall:sim_bank:read"            // 查看模拟卡和账本；不授予真实资产或调账权限。
	HGSimBankAdjustRequest        HGPermission = "mall:sim_bank:request"         // 发起调账、冻结或初始化策略申请，须复核本人 MFA。
	HGSimBankAdjustApprove        HGPermission = "mall:sim_bank:approve"         // 独立审批另一人的模拟资金申请，须复核本人 MFA。
	HGCrawlerTaskRead             HGPermission = "crawler:task:read"             // 读取持久化采集任务及关联内容。
	HGCrawlerTaskWrite            HGPermission = "crawler:task:write"            // 创建或保存采集任务；不单独授予运行能力。
	HGCrawlerTaskRun              HGPermission = "crawler:task:run"              // 调试采集请求或运行任务；保存并运行还需 HGCrawlerTaskWrite。
	HGCrawlerTaskExecute          HGPermission = "crawler:task:execute"          // 保留早期采集执行权限码；不自动等价于当前 HGCrawlerTaskRun。
	HGOpsMetricsRead              HGPermission = "ops:metrics:read"              // 读取运维指标；不等价于资产链路查询或部署执行权限。
	HGOpsRBACManage               HGPermission = "ops:rbac:manage"               // 旧 RBAC 兼容权限码；不能恢复已返回 410 的旧角色管理入口。
	HGOpsMenuRead                 HGPermission = "ops:menu:read"                 // 读取运维菜单配置。
	HGOpsMenuWrite                HGPermission = "ops:menu:write"                // 创建或管理运维菜单配置。
	HGOpsFileRead                 HGPermission = "ops:file:read"                 // 读取运维文件列表；不授予上传能力。
	HGOpsFileWrite                HGPermission = "ops:file:write"                // 通过运维接口上传文件；文件类型和大小校验仍由业务层执行。
	HGOpsBilibiliTagRead          HGPermission = "ops:bilibili_tag:read"         // 读取 Bilibili 动画标签管理配置。
	HGOpsBilibiliTagWrite         HGPermission = "ops:bilibili_tag:write"        // 创建、更新或删除 Bilibili 动画标签配置。
	HGUserDirectoryRead           HGPermission = "user:directory:read"           // 查询平台用户目录；查询本人资料不需要该管理权限。
	HGUserDirectoryWrite          HGPermission = "user:directory:write"          // 修改其他用户的资料或安全字段；本人更新无需此权限。
	HGUserDirectoryDelete         HGPermission = "user:directory:delete"         // 物理删除无关联账号；不能通过编辑权限获得。
	HGScanJobProcess              HGPermission = "scan:job:process"              // 上传本人私有扫描输入并创建作业，仍受启用条件及额度限制。
	HGScanJobRead                 HGPermission = "scan:job:read"                 // 读取本人短期作业与结果，访问必须满足本人归属和到期时间。
	HGScanJobDelete               HGPermission = "scan:job:delete"               // 撤销本人输入或作业，登记物理清理。
	HGAssetCoinBalanceRead        HGPermission = "asset:coin_balance:read"       // 查询目标用户的硬币权威余额。
	HGAssetCoinTransactionRead    HGPermission = "asset:coin_transaction:read"   // 查询目标用户的硬币资产流水。
	HGAssetCoinGrant              HGPermission = "asset:coin:grant"              // 人工赠币；继续执行限流、幂等和审计约束。
	HGAssetCoinRefund             HGPermission = "asset:coin:refund"             // 按原扣款记录退款；不允许无关联交易退款。
	HGAssetCoinCorrectionRequest  HGPermission = "asset:coin_correction:request" // 申请及查询硬币资产修正；不能自行审批或应用修正。
	HGAssetCoinCorrectionApprove  HGPermission = "asset:coin_correction:approve" // 审批硬币资产修正；审批并应用还需 HGAssetCoinCorrectionApply。
	HGAssetCoinCorrectionApply    HGPermission = "asset:coin_correction:apply"   // 应用已批准的硬币修正；不能替代双人审批。
	HGAssetPipelineRead           HGPermission = "asset:pipeline:read"           // 查询资产投影链路及检查点状态。
	HGPaymentRechargeSKURead      HGPermission = "payment:recharge_sku:read"     // 读取管理端充值档位，包括管理所需状态信息。
	HGPaymentRechargeSKUWrite     HGPermission = "payment:recharge_sku:write"    // 创建、更新或删除充值档位；不授予支付或余额修改能力。
	HGNotificationChannelRead     HGPermission = "notification:channel:read"     // 查看站内信与未接供应商渠道的真实可用状态。
	HGNotificationDeliveryRead    HGPermission = "notification:delivery:read"    // 查看站内通知投递记录，不包括私信内容。
	HGNotificationChannelSend     HGPermission = "notification:channel:send"     // 仅向本人发送有界站内试通知，不是运营群发。
	HGNotificationTemplateRead    HGPermission = "notification:template:read"    // 查询通知模板草稿；不允许发送。
	HGNotificationTemplateCreate  HGPermission = "notification:template:create"  // 创建模板草稿。
	HGNotificationTemplateUpdate  HGPermission = "notification:template:update"  // 生成新草稿版本，禁止覆盖历史版本。
	HGNotificationTemplateDelete  HGPermission = "notification:template:delete"  // 仅软删除未发布模板。
	HGNotificationTemplatePublish HGPermission = "notification:template:publish" // 双人复核后发布运营站内模板。
	HGNotificationSendCreate      HGPermission = "notification:send:create"      // 创建有界指定用户站内发送任务。
	HGNotificationSendRead        HGPermission = "notification:send:read"        // 查询本人创建的任务。
	HGNotificationSendCancel      HGPermission = "notification:send:cancel"      // 取消本人尚未完成的任务。
	HGNotificationSendApprove     HGPermission = "notification:send:approve"     // 审批另一位管理员的定时或营销任务。
	HGMediaInventoryRead          HGPermission = "media:inventory:read"          // 全平台新旧媒体元数据只读盘点；不授予内容读取或删除。
	HGMediaAssetPreview           HGPermission = "media:asset:preview"           // 管理预览独立授权；仍须校验审核状态、用途和归属。
	HGMediaAssetDelete            HGPermission = "media:asset:delete"            // 单个无引用新资源的异步清理；旧资源须另经入口、本人归属及业务状态校验。
	HGMediaSceneRead              HGPermission = "media:scene:read"              // 查阅文件场景及规划配置。
	HGMediaSceneWrite             HGPermission = "media:scene:write"             // 创建、修改、停用文件场景；不授予存储访问。
)

// hgPermissions 是编译期权限字典；新增权限须同步受控迁移，不在路由注册时写库。
var hgPermissions = [...]HGPermission{
	HGIAMRoleRead,
	HGIAMRoleGrant,
	HGIAMRoleGrantDirect,
	HGIAMApprovalApprove,
	HGVideoSubmissionRead,
	HGVideoSubmissionCreate,
	HGVideoSubmissionUpdate,
	HGMallProductCreate,
	HGMallProductUpdate,
	HGMallProductPublish,
	HGMallMerchantReview,
	HGMallProductReview,
	HGMallAttributeRead,
	HGMallAttributeCreate,
	HGMallAttributeUpdate,
	HGMallTemplateRead,
	HGMallTemplateUpdate,
	HGMallTemplateValidate,
	HGMallTemplatePublish,
	HGMallTemplateRestore,
	HGMallOrderRead,
	HGMallOrderShip,
	HGSimTradeAfterSaleReview,
	HGSimTradeOpsRead,
	HGSimTradeCarrierWrite,
	HGSimBankRead,
	HGSimBankAdjustRequest,
	HGSimBankAdjustApprove,
	HGCrawlerTaskRead,
	HGCrawlerTaskWrite,
	HGCrawlerTaskRun,
	HGCrawlerTaskExecute,
	HGOpsMetricsRead,
	HGOpsRBACManage,
	HGOpsMenuRead,
	HGOpsMenuWrite,
	HGOpsFileRead,
	HGOpsFileWrite,
	HGOpsBilibiliTagRead,
	HGOpsBilibiliTagWrite,
	HGUserDirectoryRead,
	HGUserDirectoryWrite,
	HGUserDirectoryDelete,
	HGAssetCoinBalanceRead,
	HGAssetCoinTransactionRead,
	HGAssetCoinGrant,
	HGAssetCoinRefund,
	HGAssetCoinCorrectionRequest,
	HGAssetCoinCorrectionApprove,
	HGAssetCoinCorrectionApply,
	HGAssetPipelineRead,
	HGPaymentRechargeSKURead,
	HGPaymentRechargeSKUWrite,
	HGNotificationChannelRead,
	HGScanJobProcess,
	HGScanJobRead,
	HGScanJobDelete,
	HGNotificationDeliveryRead,
	HGNotificationChannelSend,
	HGNotificationTemplateRead,
	HGNotificationTemplateCreate,
	HGNotificationTemplateUpdate,
	HGNotificationTemplateDelete,
	HGNotificationTemplatePublish,
	HGNotificationSendCreate,
	HGNotificationSendRead,
	HGNotificationSendCancel,
	HGNotificationSendApprove,
	HGMediaInventoryRead,
	HGMediaAssetPreview,
	HGMediaAssetDelete,
	HGMediaSceneRead,
	HGMediaSceneWrite,
}

// HGKnown 判断是否为已登记的路由权限；仅用于启动配置校验，不代替 IAM 授权查询。
func (hgPermission HGPermission) HGKnown() bool {
	return slices.Contains(hgPermissions[:], hgPermission)
}

// HGPermissions 返回权限字典副本，供契约检查使用；修改返回值不影响启动期校验。
func HGPermissions() []HGPermission { return slices.Clone(hgPermissions[:]) }
