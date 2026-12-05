# 商城商品发布实施进度

## 商品属性专项（`25_商品属性设计技术.md`）

按桌面 `TechSpec.md` 的 Phase 1–6 执行；以下新增工作不重新实现原商城。

| 范围 | 现有能力及差异 | 落地位置 |
| --- | --- | --- |
| 1 类目与经营范围 | `000063`、`000069`、`000092` 已有字符串类目 ID、普通/资质隔离、店铺审核和叶子校验。深度、展示路径及买家下钻目前按三级；未有店铺级可选名单。 | `commerce_category` 增量扩展、`mall_merchant` 经营名单；`hg_repository.go`、`hg_template.go` 与既有类目页面。 |
| 2 公共属性库 | 标准值内嵌在 `commerce_category_template.attributes`，没有可复用定义、选项及运维维护入口。 | 新增属性定义、分组和标准选项表；`/api/v1/commerce/admin/attributes*`、运维商城菜单、`HGTablePage` 属性列表与共用表单。 |
| 3 类目模板 | 已有实物/会员卡模板、不可变版本和现有发布 API；缺公共绑定、继承编译及历史浏览。 | 继续使用 `commerce_category_template`，在管理端编译并冻结快照，追加历史查询。 |
| 4 商家发布 | 已有服务端模板驱动、5 维/500 SKU、草稿审核、图片绑定、独立报价和库存；现有表已分别保存属性及 SKU 快照。 | `hg_specification.go`、`hg_merchant_publish_page.jsx`，补模板规则；不另建商品属性、SKU 或订单表。 |
| 5 买家目录 | 已有跨商品单 SKU 联合筛选、快捷规格及详情联动。缺同维多值、基础属性条件。 | 扩展 `/products` 和 `/products/spec-filters`；沿用有界类目游标与 `matchedSkuId`。 |
| 6 治理 | 已有 JWT/API Guard、IAM、统一错误、授权媒体、Redis 目录缓存、Kafka 商品 Outbox/Inbox。 | 复用权限、审计和事件设施；新业务保持 MySQL 权威，不修改支付、退款、媒体存储或实时库存链路。 |

兼容策略：保留旧类目 ID、现有资质限制、旧商品版本和订单。文档列出的虚拟、数字内容与本地服务不代表现有 CNY 履约能力，不以实物流程冒充；M 币导航独立保留。先本地验证，不对 `pre` / `prod` 执行迁移。ChatGPT 对话链接未返回可读内容，UI 参考本地文档及现有 MLC 组件。

### Phase 1：类目与经营范围

- `000099` 扩展五级，补齐四个一级类目及二、三级种子；如果已有商品引用父候选，不新增其子节点。独立 MySQL 8.4 初始化后统计 `16 / 101 / 99`。旧 `GET /admin/categories` 数组不变，管理端用 `?view=page&cursor=…` 分段；买家按直属节点下钻。
- `GET/POST /admin/merchant/categories` 管理已批准店铺范围，`null` 保持旧准入，`[]` 明确禁止发布。新建、编辑、提审及重新上架校验名单；不批量下架历史商品。名称与上级仍使用普通类目编辑协议。
- Go 构建、Commerce/Router 定向测试、隔离 MySQL 五级/店铺名单/原发布与正式单回归、19 项 Web 类目测试及 `build:pre` 通过。常用 debug 库首次应用 `000099` 时因类目名称的排序规则不一致停在 `99 dirty=true`；后续已备份并按现场恢复到 `102 dirty=false`，见 Phase 6。

### Phase 2：公共属性库

- `000100` 增加 `commerce_attribute_group`、`commerce_attribute`、`commerce_attribute_option`，为旧模板保留原语义 ID；分组不决定角色。选项在属性内唯一，已使用 ID 不删除；量纲和数据类型不原地改变。启用后续模板时仍可修改默认值。
- 运维商城菜单「商品属性」接 `GET/POST /admin/attributes` 与 detail、groups、edit、delete，`HGTablePage` 游标分页，独立子页共用编辑/新建表单。`mall:attribute:read/create/update` 沿用已有 IAM；迁移只引导授权给活动 `super_admin`。
- 独立 MySQL 8.4 应用 `000100`，新增真实 CRUD 集成覆盖中文前缀、重放、回填、保留停用选项和乐观锁。Go 定向包与生产入口构建、Web 58 项和 `build:pre` 通过。下一阶段使用字典为现有模板编译不可变版本。

### Phase 3：模板绑定、继承与历史

- `000101` 仅给 `commerce_category_template` 增加本层 `rules` 和发布人；商家继续读原已编译 `attributes`。为未配置且没有商品的初始可经营叶子添加起步快照，保留已有 V1 和历史隐式空模板。受监管、暂无履约类型的节点不开放发布。
- 父节点可发布继承配置；子节点可覆盖、排除普通属性，但不可改写或排除强制合规项。模板保存编译，发布前重复编译并拒绝已变化的依赖结果；父模板后来变化不会自动修改子节点历史。新增 `/admin/categories/template/validate`、`/history` 和现有读取的指定版本参数。
- 在独立 MySQL 验证字典白名单、父模板发布、强制合规不可排除、显式吸收父级新版以及原子历史快照。扩展浏览器验收发现公共绑定编辑器回调未接通；修复后，覆盖默认值随新版本保存并发布，旧版仍可读取。Commerce/Router/IAM 测试、Go 生产构建及 Web 构建通过。

### Phase 4：商家发布、模板升级和 SKU

- `000102` 给 `commerce_product_version` 增加 `custom_specs_json`、`attribute_filter_pairs_json`，给 `commerce_sku` 增加 `filter_pairs_json`。不补写历史行；私有规格属于特定 SPU 内容版本，商品和订单主键、历史哈希、已审核报价与实时库存不迁移。
- 商家通过 `GET /api/v1/commerce/categories?view=publish` 和 `/categories/template` 获取可经营类目及对应版本的六类属性。不按类目名称写死表单；支持条件必填、计量值、标准值、商品授权媒体及可编辑默认值。`POST /merchant/products`、`/edit`、`/submit` 沿用幂等、乐观版本、店铺归属和审核流程。
- 私有 `dim_` / `cv_` 标识、旧 `custom:` 值和排序后的 SHA-256 组合身份保持兼容；改显示名不换 SKU ID，归入公共标准值只影响检索。旧草稿可沿用原模板和 SKU 集合；改动集合时须显式升级并重新提交审核，已上架版本在审核切换前不变。
- `TestHGPrivateSKUIdentityMySQL`、`TestHGStructuredPublishLifecycle` 在隔离 MySQL 验证了续编恢复、SKU ID 保持、库存独立和合规值不泄露。浏览器验证了商家读取平台新发布的默认值、编辑且切换步骤不丢失。

### Phase 5：买家同 SKU 筛选

- `GET /products/spec-filters?categoryId=…` 只发布当前类目模板中允许公开筛选的枚举。例：`GET /products?categoryId=…&filterType=PHYSICAL&specs=color%3Dblack%7Cwhite%2Csize%3Dl` 表示「黑或白」且「L」，两组销售条件必须命中同一件未停售的已发布 SKU。基础属性查同一已审 SPU 快照；带标准别名的自定义值可命中，商品专属名称不进入全局筛选选项。
- 最多 8 个筛选组、每组 8 个值、参数 1536 字节；目录每次取最多 21 个候选 SPU，按 `(category_id,sale_status,id)` 分页，再在商品发布版本的 SKU 内比较。稀疏命中可能出现可继续的空页。保留 `matchedSkuId` → 详情 `?skuId=`，快捷选规格和价格联动仍走既有接口；不承诺跨类目搜索或未建立的全文索引。
- `TestHGCommerceCombinedSKUFilterMySQL` 验证跨两个 SKU 不误收、同维 OR、忽略停售 SKU、基础属性与标准别名联合命中。相关 Go、Web 与构建验证见下表。

### Phase 6：权限、审计、缓存、事件和上线

- IAM：属性库按 `mall:attribute:read/create/update` 拆分，标准值管理和软停用复用 `update`。类目、模板和店铺范围保留平台 `mall:merchant:review`；商家沿用本店 `mall:product:*` 与实际资源归属校验。绑定字典的运维页面还需公共属性读取权限。未拆分额外模板权限，未新增商家申请公共属性流程，也未自动扩大既有角色授权。
- 审计：类目、字典、标准值、模板发布、店铺名单写 `iam_audit_logs`，记录动作、执行人、目标、可用链路 ID 和变更摘要；模板保存发布前后版本及变化属性 ID。启用 `kafka.business.consumers.commerce_catalog` 时同事务写既有 Outbox，消费者只按权威审计推进同实体 Inbox，不改商品、价格或库存。重放与乱序不回退；缺失审计的无效事件走终止错误处理，存储故障向上传递。事件使用业务主 topic 和独立 `group_id`，不另外建 topic 或生产表；并行投递不依赖严格到达顺序。
- Redis：只缓存已发布模板，key 包含类目、商品类型、版本及发布时间，值最大 256 KiB，TTL 为 4 小时加 0–179 秒抖动。MySQL 每次决定当前版本和经营资格；不缓存可变指针、权限或店铺名单，也不依赖 Kafka 刷键。Redis 失败回源，跳过回填；模板复用既有池，读写套接字分别限时 50 ms，这不是整体请求的延迟承诺。
- Kafka 灰度前先更新目录消费者，避免旧成员把治理消息当未知事件直接提交位点。保持独立 `group_id`，不要通过重置现有消费位点补历史：关闭开关时有事务审计、无治理 Outbox，不自动补发。观察 Outbox 最老待投递、重试/死信与消费组 lag。单节点验收不能代替多副本故障转移和长时间积压恢复测试。

| 商品属性专项验收 | 实际结果 |
| --- | --- |
| 隔离 MySQL 8.4 | 正向应用 `000099`–`000102` 后只读确认 `102 dirty=false`；启用节点 `16 / 101 / 99`。类目、字典、继承、SKU、订单及筛选相关集成用例通过。 |
| 常用本机 debug | `127.0.0.1:3306/HG_MLC_DB` 已恢复到 `102 dirty=false`。核验原 `000099` 两处 DDL 已生效、`000100` 尚未开始；先完整备份并校验压缩流，再仅执行校正后的种子 SQL，补齐 185 个二、三级节点，57 个原有类目保持不变。核验无剩余应补种子后执行获准的 `force 99`，再正向应用 `000100`–`000102`，新增 73 个起步模板。16 个标准根全部存在，保留本地自建类目后启用数为 `28 / 114 / 99`。商品、内容版本、SKU、库存及两类订单记录数与迁移前一致；主服务 `NewSQLManager` 初始化通过，未启动全套后台任务。 |
| Go / React | `go build -tags production .`、商城/IAM/Router/Redis/Kafka/Outbox 定向 Go 测试通过。启用隔离 MySQL/Redis 的 `go test -race -tags production ./internal/modules/commerce/... ./internal/pkg/hg_router ./internal/consumer/commerce_catalog` 通过；Web 定向 Node 测试 83 项、`build:pre`、`build:release` 通过。Vite 有既有混合导入和大 chunk 提示。 |
| Redis 故障 | `TestHGPublishedTemplateCacheRedisMySQL` 使用真实 Redis 验证 TTL 与发布版本切换，另以无响应连接注入故障，读取带历史版本的模板约 51 ms 回源。本地单次结果，不是压测或 Redis 高可用切换。 |
| Kafka 实际投递 | `TestHGGovernanceOutboxInboxMySQL` 验证重复、乱序及缺失审计；加 `MLC_COMMERCE_TEST_KAFKA_ADDR` 在一次性 Kafka 3.7.1 和独占 MySQL 验证三条提交事件：producer 未装配时保留待重试，恢复后全部投递，新消费组从主题起点推进真实 Inbox。未模拟 broker 掉线、换主、DLQ 或网络分区。 |
| 真实鉴权及浏览器 | `TestHGCommerceAttributeHTTPMySQL` 以 JWT、API Guard、IAM、Redis 会话和真实 MySQL 验证 403、CRUD、回填和过期版本 409。修正 React `scripts/hg_commerce_attribute_e2e.mjs` 的 Vite 入口及 Chrome 生命周期，Chrome 1280/390 在隔离代理跑通属性管理、模板编译/保存/发布/历史、商家编辑默认值、买家同 SKU 联合筛选及链接携带 `matchedSkuId`。使用隔离代理，不是共享 `5174` 或生产部署。 |
| 真实对象存储 | 用一次性 SeaweedFS 4.51 和隔离 MySQL 调用商城媒体服务，验证上传/读回 PNG 字节、商品与 SKU 绑定、已绑定图片不能被未用图片入口删除。未写常用 debug 对象桶，未测试实际部署的 CDN 和代理。 |
| 数据库回退 | 已复核 `000099`–`000102` down 的保护条件；只读确认 `000099` 的普通仅导航节点保护实际有命中。按本次授权不执行 down 或恢复备份；在校验种子完成后执行的 `force 99` 是确认迁移水位，不是回退演练。 |

**上线与恢复边界**

1. 常用本机 debug 的健康护理、虚拟商品、本地生活三个根经核实没有现有或历史人民币商品引用，按确认保留普通一级类目（`regulated=0, publish_enabled=1`），未改其名称、ID 或原记录。发布仍只允许合格末级；有资质要求或未具备 CNY 履约能力的子类目仍按既有发布规则，不以实物流程冒充。此恢复仅适用于已核实的本机故障；其他环境发现 dirty 时不可套用版本标记。
2. 获准环境先复核基线、备份、复制延迟、锁表窗口和索引，停商城类目、模板和商品的写流量，使用既有迁移入口顺序升级至 `103 clean`，再统一切换 Go 和 Web。旧 Go 二进制不识别经营名单、仅导航标识及合成快照，不能混跑写入或直接开写降级。Down 保护四/五级、仅导航节点、经营名单、非种子属性及新增授权、编译模板引用和商品属性快照；已有合成快照时 `000103` 禁止 down，优先前向修复。停写并独立预检全部回退前提；迁移工具即使在 guard 拒绝时也可能先标 dirty。
3. 保持 `debug` 隔离模拟；没有对 `pre`/`prod` 迁移、支付或退款。生产仍需代表性 `EXPLAIN`、热点 SKU 压测、Redis 多实例故障、部署代理/媒体以及授权回退演练。重点看父类目聚合排序、JSON 比较、池等待、锁等待、P95/P99 和积压；不将本机测试外推为生产容量。

### 后续修正：新商品表单自动继承（`000103`）

- 原因：商家原先只读叶子自己已发布的模板。`DIG-0001`「数码影音」实物 V3 已发布，`DIG-0001-02-PC`「电脑」只有待发布的空 V2，旧读取就退回隐式空 V1。修正后按类目 ID 和真实父链合并同商品类型的已发布规则，而不是匹配同名的 `MLC-DIGITAL`。已有 V3 无须重发；「适配型号」「品牌」都是 `basic`，出现在「分类与属性」，不生成 SKU。
- `GET /categories?view=publish` 仍只列店铺可经营的启用普通叶子；`hasTemplate` 计入可继承的实物源模板。`GET /categories/template` 不带 `version` 时读当前规则：子类可覆盖或排除普通属性；上级强制合规项优先于旧排除、旧覆盖。若本层明确只启用会员卡，不因实物继承而放开；会员卡仍要求叶子已发布同类型模板。尚未发布的本层草稿不参与继承。合并后超上限或条件引用冲突时拒绝新稿，须修正运维规则，不降级为空模板。
- 若当前规则不同于叶子原快照，响应的 `templateVersion` 是叶子基准版本，`templateFingerprint` 标识本次实际显示的规则。商家创建或显式升级时带回两者，Go 在商品事务中按权威规则校验；候选过期返回 `MALL_CATEGORY_TEMPLATE_CHANGED`（HTTP 409），Web 提示升级并保留图片及兼容的已有输入。保存后商品只引用固定的新快照版本，按类目、类型、指纹去重；显式读取旧 `version` 仍返回原快照。运维草稿、发布历史、旧商品及订单不回填、不改写。已保存旧稿按原规则回读和提审；更换过期规范下的 SKU 集合须先升级。旧协议不能借新建、换类目或续写绕过已发布的实物祖先模板。
- 每个类型用一条有界父链查询，最多取五个已发布源版本；没有本层实物模板时另查会员独占准入。发布父模板不扫描/写入子树；保存商品时复用已有叶子锁，首次成功使用某份合成规则才新增一行。保存以事务内重新读取到的规则为准，不与所有父节点发布争抢写锁。当前规则与买家筛选从 MySQL 读取，不走可能过时的叶子缓存；历史快照仍走版本及发布时间缓存。生产须实测热点叶子、历史版本量、连接池和 P95/P99。
- 局部验收：隔离 MySQL 8.4 与常用本机 `debug` 均由 102 正向升至 `103 dirty=false`。常用库只读核对 `DIG-0001` V3、电脑继承的两个 `basic` 字段及保留的未发布 V2；未重放本机的发布 POST。Go `production` 构建、隔离 MySQL/Redis 商城及 Router `-race`、错误码历史检查通过；隔离夹具覆盖父级更新、旧请求拒绝及幂等重放、子类覆盖与排除、新增强制合规、历史快照/Redis 和升级前后同款 SKU ID。
- Chrome 1280/390 通过真实签名代理验证仅叶子可选、已有本层模板可继承上级新增字段、默认值可编辑。扩展到浏览器写入时，原属性集成夹具使用仅限管理员的授权适配器，商家 POST 被拦截为 403；未覆盖浏览器真实保存及 409 升级，保存及过期校验已在隔离 MySQL 的服务层通过。Web 两套构建通过；定向 Node 83 通过、1 项既有类目操作链接数量断言失败（期望 2，实际含「属性模板」为 3，未改断言）。
- 本机使用时重启 Go debug，再刷新发布页；没有重启用户正在运行的服务。未操作 `pre` / `prod`，未执行 down，未改正式 CNY 或 debug 模拟交易链路。

## 早期商品发布与交易基线（`24_商品发布技术方案.md`）

按 `TechSpec.md` 的顺序实施。Phase 1–4 已实现发布、浏览和同 SKU 组合筛选；Phase 5 已交付购物车、隔离模拟交易及正式实物结算业务代码。真实收款适配器尚未装配。Phase 6 已接入治理与投影，生产容量和真实依赖的端到端验收尚未完成。

| 阶段 | 已实现 | 数据与兼容性 |
| --- | --- | --- |
| 1 类目与模板 | 商家从 `GET /api/v1/commerce/categories?view=publish` 读取可经营叶子类目。平台可编辑和发布属性模板，模板默认值允许商家修改。 | `000092` 复用 `commerce_category`，新增 `commerce_category_template`，初始化常用类目及手机、T 恤、图书、零食、店铺会员卡五套模板。普通类目树和 M 币虚拟导航保留原行为。 |
| 2 草稿与 SKU | `hg_merchant_publish_page.jsx` 提供四步发布、图片预览、组合排除、草稿续编和提审。服务端按稳定属性 ID、值 ID 和规范化哈希校验 SKU。 | `000093` 保留原 SPU、内容版本、SKU 快照和创建幂等记录，用 `commerce_sku_identity` 复用跨版本 SKU ID 和库存编码。不迁移旧 CNY 或 M 币商品及订单。 |
| 3 价格与库存 | 新 SKU 审批通过后初始化库存；已审核 SKU 通过独立入口改价、盘点和停售，预占、释放与扣减继续走原订单事务。 | `000094` 新增 `commerce_sku_offer`。价格使用整数分；新内容审批不覆盖现有报价和实时库存。盘点检查版本并写审计。 |
| 4 审核与买家页面 | 编辑期间保留旧线上版本，平台可审核和封禁，商家可上/下架。`hg_commerce_catalog_page.jsx` 分页展示摘要、按需加载规格；`hg_product_detail_page.jsx` 恢复 `?skuId=` 并联动价格、照片和可售状态。 | `000095` 新增 `commerce_product_projection`。列表不加载完整 SKU；详情版本不匹配时不混用。封禁后新查询和新建单检查 MySQL 状态。 |
| 5 交易与会员 | 登录用户购物车、服务端试算、本店会员优惠、权益方案版本和 SKU 绑定。隔离 debug 渠道验证了支付后发放、重复回调幂等、退款撤销。 | `000096` 新增 `commerce_cart_item`、`commerce_membership_plan`、`commerce_membership_order`、`commerce_membership_grant`，复用 `trade_order`、`trade_order_item`。按单 SKU 模拟结算，仅清理由本次结算匹配的本人购物车行。 |
| 6 投影与治理 | MySQL 同步计算价格摘要，Redis 按版本缓存摘要；可选 Kafka 目录投影按商品版本推进 Inbox。复用 API Guard、统一错误码、IAM 和商城媒体。 | `000097` 新增 `commerce_catalog_inbox`、`commerce_product_ban`。旧事件不覆盖新版本。Kafka 消费和商品 Outbox 默认关闭，无需开启 Kafka 才能获得同步投影。 |

## 关键边界

- 商家写操作通过既有 IAM 权限、当前账号的店铺作用域和数据库资源归属校验；平台审核不代替商家身份，禁止自审。续编可复用本商品的授权图片；规格专图必须在本版本的图片列表内，已绑定到商品的旧图不会由未用图清理入口删除。
- 当前最多 5 个销售维度、500 款 SKU，前端矩阵每页 25 款、批量报价和盘点每次最多 50 款；购物车最多 50 款，单款最多 10 件、会员卡限 1 件。热门商品行锁、旧商品摘要回退查询及数据库连接池仍需实测。
- Redis 命中前检查 MySQL 中商品、店铺、类目是否可见及商品版本；摘要 TTL 为 90–119 秒，失败回源，库存和成交定价不经缓存。50 ms 仅为缓存调用的上下文预算，实际失败时延还受共享 Redis 客户端的套接字超时影响。
- Kafka 沿用现有业务主 topic。`kafka.business.consumers.commerce_catalog` 启用时需独立 `group_id`；消息只携带版本游标，消费端从 MySQL 重算，不从事件写入实时价格或库存。
- `debug` 模拟交易仍只按配置试算 M 币，不执行钱包扣减、不注册正式 `/checkout` 路由。旧 M 币发布、支付和订单保持原行为。

## 正式结算与同 SKU 筛选

- Go 只有当进程 `SERVER_ENV` 和已加载配置均为相同的 `pre` 或 `prod` 才注册正式 `/api/v1/commerce/checkout/*`。Web 仅在 `pre` / `release` 构建注册 `hg_commerce_checkout_page.jsx`，下单入口还需 `GET /checkout/capabilities` 返回 `enabled: true`。本仓库未提供微信或支付宝适配实现，默认拒绝正式建单，不会降级为模拟付款。
- 部署接入时通过 `buildMLCApplication` → `commerce/module.HGRegisterModules` 注入 `commerce.HGFormalCheckoutConfig` 及 `HGFormalGateway`。渠道需保证使用 `PaymentID` / `RefundID` 幂等，验证签约商户、币种、金额与外部标识，只有确定不会再扣款才返回关闭。浏览器只能发起付款或请求服务端查证，不能提交收款事实。托管收款页限配置的 HTTPS 主机。
- `000098` 新增正式订单通道标记、`commerce_checkout` 和 `commerce_group`。正式实物下单对同一订单原子预占库存、扣除已明确确认的 M 币、记原流水，再建立待付现金单；现金至少付 1 分。抵扣比例与上限由正式结算配置；服务端拒绝过时的确认金额，Web 修改输入即清除旧报价。未付关闭及现金退款确认后按原扣币流水幂等返还，沿用现有钱包退款批次规则。
- 拼单固定商品、SKU 和开团价，每名买家一件、同一用户每团一次，默认两人、24 小时（可配置 2–10 人，15 分钟至 24 小时）。每单最多 15 分钟付款，团上限 50 条累计参与记录。只按已确认收款计数；成团才转已售并允许发货。未成团或关闭竞态已收到的款项记录原路退款，未知结果不会标记退款成功。
- 查询 `/products/spec-filters?categoryId=…` 取得已发布模板的标准筛选项；`/products?categoryId=…&filterType=PHYSICAL&specs=color%3Dblack%2Ccapacity%3D256gb` 仅匹配普通叶子类目内同一已发布 SKU。先按类目、上架状态与 ID 索引取最多 21 个 SPU，再核对其有界 SKU；继续游标按已扫描商品推进，稀疏结果可能出现空页。暂不做跨类目及自定义规格值检索。

## 历史验证记录（属性专项之前）

| 范围 | 结果 |
| --- | --- |
| 本机 debug MySQL | 已应用 `000092`–`000097`，`go run ./cmd/hg_config_check --env=debug --check=migration-version` 得到 `migration_version=97 dirty=false`；本轮未重跑迁移。 |
| 真实库集成 | 本轮在 `SERVER_ENV=debug MLC_COMMERCE_INTEGRATION=1` 下，用 `go test -tags production ./internal/modules/commerce -run '^测试名$' -count=1 -v` 分别复验通过 `TestHGStructuredPublishLifecycle`、`TestHGMemberCartAndPaidEntitlement`。此前 `TestHGCommerceDebugLifecycle` 通过，覆盖 100 个并发请求争抢 10 件库存、取消释放、重新核价及重复模拟支付。乱序和重复投影测试调用真实 MySQL Inbox，不经过 Kafka broker。 |
| Go 编译与定向测试 | `go build -tags production` 根入口通过，产物在工程外。`go test -tags production ./internal/modules/commerce/... ./internal/pkg/hg_router ./internal/pkg/config ./internal/infrastructure/kafka ./internal/pkg/kafka ./internal/consumer/commerce_catalog -count=1` 通过；该命令默认不启用写库集成用例。 |
| SKU 微基准 | `BenchmarkHGStructuredMatrix500` 在本机 Apple M2 Pro 测得 `844611 ns/op`、`625261 B/op`、`4020 allocs/op`。仅测 500 款 SKU 的 Go 校验与哈希，不包含数据库、网络或页面吞吐。 |
| Web | Node `v24.7.0` 下商城与签名测试共 78 项通过；`npm run build:pre` 通过，Vite 提示混合导入及部分产物超过 500 kB。 |
| 浏览器 | Headless Chrome 在 1280 / 390 px 验证编辑默认属性、图片预览、4 款组合排除 1 款后提审；验证列表懒加载 SKU、详情按 URL 恢复、购物车改数量和移除。修正详情与购物车窄屏横向溢出。使用隔离夹具响应，不是登录代理或对象存储的实测。 |
| 已知全量阻塞 | 此前 `go test -tags production .` 在非商城的 `TestHGIMPrivateUploadCannotSignSealedOrUnboundedObjects` 和 `TestHGIMCallTokenRechecksAuthorityAfterRoomCreation` 失败，本轮未修改或重复运行。 |

正式结算补充验收：

- 本机 `debug` MySQL 从 `97` 升到 `98`，迁移检查 `migration_version=98 dirty=false`。未对 `pre` 或 `prod` 执行 DDL。
- 加载本机 `debug` 库后，用测试进程内适配器验证正式路由隔离、错金额不入账、同一团最后席位并发、确认后成团及发货、取消竞态和超时未成团退款。真实钱包 SQL 验证了扣四枚和重复返还不多退；钱包、流水和 Outbox 测试事务全部回滚，不投递 Kafka。
- 同 SKU 组合过滤在真实 MySQL 验证，跨两个 SKU 分别匹配的商品不被误收。原 `debug` 订单、库存及会员权益测试回归通过。Go `production` 构建、定向包测试、React `build:pre` / `build:release`、78 项 Web 测试通过；Chrome 390 px 夹具通过禁用状态、抵扣确认、开团待成团及组合检索联动。未发起真实渠道请求。

## 交易基线的后续验收

1. 用有权限的隔离账号，通过实际部署代理验收完整商家、平台审核员、买家链路及 CDN。属性浏览器和 SeaweedFS 媒体验收已在本机隔离完成，不代替部署验证。
2. Kafka 单节点投递和 Redis 单次故障已在属性专项验证；真实生产拓扑下的抖动、积压恢复和吞吐仍需单测之外的专项验收。
3. 正式上线前需装配签约渠道，在隔离 `pre` 验证真实支付、取消与迟到收款竞态、退款最终状态、钱包退款批次政策和资金对账，并监控待对账积压。正式会员购买、商户清结算及多 SKU 合并结算不在本轮开放范围。
