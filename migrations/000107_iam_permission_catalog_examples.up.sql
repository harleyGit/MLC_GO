USE HG_MLC_DB;

-- 按唯一索引 uk_iam_permission_code 定位至多 59 个已登记的系统项，只填真正的空串。
-- 单条 UPDATE 原子保存示例并递增目录编辑版本，避免旧编辑页覆盖；不推进 IAM 授权策略版本。
-- 不登记缺失的编码，不改权限说明、已有示例或自定义项；已补齐时重跑不会再次更新。
UPDATE iam_permissions FORCE INDEX (uk_iam_permission_code)
SET example_text = CASE permission_code
    -- 角色与审批
    WHEN 'iam:role:read' THEN '在角色管理中查看员工的角色绑定，或确认角色已选的权限；只能查看，不能授权。'
    WHEN 'iam:role:grant' THEN '为新同事发起一项限定店铺范围的角色授权申请；申请需验证本人 MFA，提交不代表立即生效。'
    WHEN 'iam:role:grant_direct' THEN '为同事即时授予可委派的非超级管理员角色；还需 iam:role:grant 和本人 MFA，不能给自己授权。'
    WHEN 'iam:approval:approve' THEN '复核另一位管理员提交的角色授权申请，确认角色和作用域后通过或拒绝；还需 iam:role:grant 和本人 MFA。'

    -- 投稿与商城
    WHEN 'video:submission:read' THEN '此编码用于标识投稿只读能力，例如核对稿件状态；当前没有由此编码单独放行的投稿接口，稿件可见范围不变。'
    WHEN 'video:submission:create' THEN '创作者上传一段视频，为自己建立新稿件并填写标题；不允许代他人创建投稿。'
    WHEN 'video:submission:update' THEN '为本人被退回的投稿修改标题或简介后重新提交；不能编辑他人的稿件。'
    WHEN 'mall:product:create' THEN '审核通过的商家在本人店铺新增一件商品草稿；创建成功不代表已审核或已上架。'
    WHEN 'mall:product:update' THEN '为本店草稿修改商品标题或主图；已上架商品的编辑仍要经过适用的审核流程。'
    WHEN 'mall:product:publish' THEN '把本店商品提交审核，审核通过且满足上架条件后再上架；此权限不能代替审核。'
    WHEN 'mall:merchant:review' THEN '打开商城待审列表，核对另一家店铺提交的商品资料后决定通过或驳回；仍禁止自审。'
    WHEN 'mall:product:review' THEN '此编码保留给独立商品审核。现阶段处理待审商品必须走商城统一审核入口，单独持有此码不能通过审核。'
    WHEN 'mall:attribute:read' THEN '配置商品类目前，查询公共属性「颜色」已有的标准值；不允许修改属性。'
    WHEN 'mall:attribute:create' THEN '新增公共商品属性「材质」，并同时录入「棉」「亚麻」等标准值；不会自动改动商品或已发布模板。'
    WHEN 'mall:attribute:update' THEN '维护公共属性的名称或停用不再使用的标准值；不直接改写已经发布的模板。'
    WHEN 'mall:order:read' THEN '商家查询本店已付款订单并核对待发货明细；不能查看其他店铺订单或凭此权限发货。'
    WHEN 'mall:order:ship' THEN '商家给本店一笔已付款且可发货的订单填写承运方和运单号，再确认发货。'

    -- 采集与运维
    WHEN 'crawler:task:read' THEN '在采集任务列表核对已有任务配置和关联内容；不会启动任务。'
    WHEN 'crawler:task:write' THEN '保存一项对已获准来源的采集任务供后续使用；仅保存不会运行，保存并运行还需 crawler:task:run。'
    WHEN 'crawler:task:run' THEN '在已获准的采集来源上调试请求并核对字段识别结果；若要保存并运行，还需 crawler:task:write。'
    WHEN 'crawler:task:execute' THEN '用于识别历史角色里的旧采集执行能力；当前调试或启动任务应检查 crawler:task:run，旧码不能替代。'
    WHEN 'ops:metrics:read' THEN '用于标识运维指标的只读能力，例如查看请求统计；当前仅凭此码不会开放独立监控端点或资产链路。'
    WHEN 'ops:rbac:manage' THEN '核对历史运维角色时识别旧 RBAC 管理能力；旧角色管理接口已退役，新授权须走 IAM。'
    WHEN 'ops:menu:read' THEN '检查运维后台已登记的菜单及其入口配置；只能读取列表，不能新增菜单。'
    WHEN 'ops:menu:write' THEN '为后台新增一个运维菜单入口；菜单是否显示不代替该业务接口本身的权限校验。'
    WHEN 'ops:file:read' THEN '在运维文件列表确认之前上传的素材是否存在；不允许凭此权限上传。'
    WHEN 'ops:file:write' THEN '通过运维文件入口上传一张素材图片；仍需符合允许的文件类型和大小限制。'
    WHEN 'ops:bilibili_tag:read' THEN '查看 Bilibili 动画标签字典，核对「科幻」标签是否已存在。'
    WHEN 'ops:bilibili_tag:write' THEN '新增「科幻」动画标签，或更正已有标签名称；不涉及修改视频投稿。'

    -- 用户、资产与支付
    WHEN 'user:directory:read' THEN '在用户管理页查询平台账号，核对列表中显示的资料；查看本人资料无需此管理权限。'
    WHEN 'user:directory:write' THEN '管理员在用户管理中更正另一位用户的昵称；此权限不等于账号删除权限。'
    WHEN 'user:directory:delete' THEN '管理员清理误建的测试账号；不能删除本人，且服务端须确认目标没有阻止删除的关联数据。'
    WHEN 'asset:coin_balance:read' THEN '处理余额咨询时查询目标账号的硬币权威余额；此权限不能发币或修改余额。'
    WHEN 'asset:coin_transaction:read' THEN '处理扣款争议时查看目标账号的近期硬币流水，区分扣款、赠币和退款记录。'
    WHEN 'asset:coin:grant' THEN '为指定用户补发一笔活动奖励，填写业务依据和原因；赠币记流水及审计，不替代充值。'
    WHEN 'asset:coin:refund' THEN '取消一笔硬币消费后，引用原扣款流水发起退款；累计退回额度不得超过原扣款。'
    WHEN 'asset:coin_correction:request' THEN '对账发现余额有差异时，附工单号和原因提交硬币修正申请；申请不会立即更改余额。'
    WHEN 'asset:coin_correction:approve' THEN '复核另一位管理员提交的硬币修正工单；当前审批并应用入口还需 asset:coin_correction:apply。'
    WHEN 'asset:coin_correction:apply' THEN '由非申请人复核工单并应用余额修正；当前入口同时检查 asset:coin_correction:approve，不能单独改余额。'
    WHEN 'asset:pipeline:read' THEN '排查硬币统计延迟时查看资产投影的状态及检查点；不启动重建或补偿。'
    WHEN 'payment:recharge_sku:read' THEN '在充值档位管理中核对 10 元档的金额与启用状态；不允许修改档位。'
    WHEN 'payment:recharge_sku:write' THEN '创建或停用一个 10 元充值档位；此权限只维护档位配置，不代用户付款或改余额。'

    -- 通知
    WHEN 'notification:channel:read' THEN '在通知管理中检查站内信是否可用，以及其他渠道是否已接入；不会发送消息。'
    WHEN 'notification:delivery:read' THEN '排查维护提醒时查询站内通知的投递记录；不用于读取用户私信。'
    WHEN 'notification:channel:send' THEN '给当前登录的管理员自己发送一条站内试通知，验证通知入口；不能向其他用户发送。'
    WHEN 'notification:template:read' THEN '查看「计划维护」通知模板的草稿或发布版本；只读权限不能编辑、发布或发消息。'
    WHEN 'notification:template:create' THEN '新建一份「计划维护」站内通知模板草稿；保存草稿不会通知任何用户。'
    WHEN 'notification:template:update' THEN '修改「计划维护」的标题和正文并保存新草稿版本；不覆盖历史版本。'
    WHEN 'notification:template:delete' THEN '软删除一份误建且未发布的模板草稿；不能删除已发布的模板。'
    WHEN 'notification:template:publish' THEN '复核并发布一份供运营选择的站内通知模板；通常由另一位管理员复核，发布本身不会发消息。'
    WHEN 'notification:send:create' THEN '用已发布的站内发送模板为一批指定用户创建维护提醒任务；定时任务或营销任务须先审批。'
    WHEN 'notification:send:read' THEN '查看本人创建的维护提醒任务进度；已处理人数不等于已阅读人数。'
    WHEN 'notification:send:cancel' THEN '取消本人创建且未完成的站内通知任务，阻止后续投递；已经入箱的消息不会撤回。'
    WHEN 'notification:send:approve' THEN '复核另一位管理员提交的定时维护通知，核对文案后批准；审批不会提前计划发送时间。'

    -- 媒体
    WHEN 'media:inventory:read' THEN '在「全部媒体资源」按场景筛选商品主图并核对引用状态；只给元数据读取能力，不含预览或删除。'
    WHEN 'media:asset:preview' THEN '在媒体盘点页预览用户当前保存的站内头像；还需 media:inventory:read，不授予任意文件下载权限。'
    WHEN 'media:asset:delete' THEN '预约清理本人的一份符合条件的废弃上传，可在 15 分钟内撤销；还需 media:inventory:read，且由服务端复核归属和状态。'
    WHEN 'media:scene:read' THEN '查看某文件场景允许的媒体类型和上传大小；不能修改配置。'
    WHEN 'media:scene:write' THEN '调整自定义上传场景的大小上限；还需 media:scene:read，逻辑删除场景也不会删除已有文件。'
    ELSE example_text
END,
    catalog_version = catalog_version + 1
WHERE catalog_managed = 0
  AND CHAR_LENGTH(example_text) = 0
  AND permission_code IN (
      'iam:role:read', 'iam:role:grant', 'iam:role:grant_direct', 'iam:approval:approve',
      'video:submission:read', 'video:submission:create', 'video:submission:update',
      'mall:product:create', 'mall:product:update', 'mall:product:publish', 'mall:merchant:review', 'mall:product:review',
      'mall:attribute:read', 'mall:attribute:create', 'mall:attribute:update', 'mall:order:read', 'mall:order:ship',
      'crawler:task:read', 'crawler:task:write', 'crawler:task:run', 'crawler:task:execute',
      'ops:metrics:read', 'ops:rbac:manage', 'ops:menu:read', 'ops:menu:write', 'ops:file:read', 'ops:file:write',
      'ops:bilibili_tag:read', 'ops:bilibili_tag:write',
      'user:directory:read', 'user:directory:write', 'user:directory:delete',
      'asset:coin_balance:read', 'asset:coin_transaction:read', 'asset:coin:grant', 'asset:coin:refund',
      'asset:coin_correction:request', 'asset:coin_correction:approve', 'asset:coin_correction:apply', 'asset:pipeline:read',
      'payment:recharge_sku:read', 'payment:recharge_sku:write',
      'notification:channel:read', 'notification:delivery:read', 'notification:channel:send',
      'notification:template:read', 'notification:template:create', 'notification:template:update',
      'notification:template:delete', 'notification:template:publish',
      'notification:send:create', 'notification:send:read', 'notification:send:cancel', 'notification:send:approve',
      'media:inventory:read', 'media:asset:preview', 'media:asset:delete', 'media:scene:read', 'media:scene:write'
  );
