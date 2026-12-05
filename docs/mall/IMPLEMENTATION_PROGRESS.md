# 商城商品发布实施进度

## 阶段进度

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

## 验证记录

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

## 未交付与后续验收

1. 用有权限的隔离账号，通过本机 `5174` 代理验收商家、平台审核员、买家及真实媒体上传和历史图保护。匿名请求仅验证 API Guard 拒绝，不算登录验收。
2. 在获准的环境中验证 Redis 故障回源时延、真实 Kafka Outbox 到 Inbox、乱序重投及积压恢复。用接近生产数据量的索引、热点 SKU 和失败场景压测，记录延迟、锁等待、连接池及消息积压；目前不能承诺生产并发容量。
3. 正式上线前需装配签约渠道，在隔离 `pre` 验证真实支付、取消与迟到收款竞态、退款最终状态、钱包退款批次政策和资金对账，并监控待对账积压。正式会员购买、商户清结算及多 SKU 合并结算不在本轮开放范围。
