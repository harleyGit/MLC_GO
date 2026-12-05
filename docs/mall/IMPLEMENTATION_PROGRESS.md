# 商城商品发布实施进度

## 阶段进度

按 `TechSpec.md` 的顺序实施。Phase 1–4 的发布和浏览主链已实现；Phase 5 已交付购物车和隔离模拟交易，Phase 6 已接入治理与投影，但尚未完成生产容量和真实依赖的端到端验收。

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
- M 币只按本人余额与配置（`MLC_COMMERCE_QUOTE_COINS_PER_CENT`、`MLC_COMMERCE_QUOTE_COIN_CAP_BPS`）试算，不扣减或冻结钱包。旧 M 币发布入口移至 `hg_merchant_coin_publish_page.jsx`，保留原订单和支付。CNY 正式支付保持关闭，拼单价仅展示。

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

## 未交付与后续验收

1. 用有权限的隔离账号，通过本机 `5174` 代理验收商家、平台审核员、买家及真实媒体上传和历史图保护。匿名请求仅验证 API Guard 拒绝，不算登录验收。
2. 在获准的环境中验证 Redis 故障回源时延、真实 Kafka Outbox 到 Inbox、乱序重投及积压恢复。用接近生产数据量的索引、热点 SKU 和失败场景压测，记录延迟、锁等待、连接池及消息积压；目前不能承诺生产并发容量。
3. 当前目录仅按类目游标筛选，支持单商品快捷规格；未实现跨商品按同一 SKU 组合检索。正式 CNY 收款清结算、真实 M 币抵扣、拼单成交和多 SKU 合并结算均未交付。
