# Media 模块：隔离上传、审核封存与延迟清理

本模块采用 SeaweedFS S3 Gateway；文件从浏览器直接传至私有隔离桶，调用方必须提交 `purpose`。MySQL 保存会话、资源、引用和可恢复删除任务。隔离对象键为 `quarantine/{随机32位ID}`，符合现有 IM 审核器严格协议；业务场景和文件类型在元数据与上传策略中隔离，不在 Key 中透出。审核器尚不支持 GIF/字幕，初始化对此类申请失败关闭。**不要把新模块 `asset_id` 直接传给旧的 IM、商城或头像接口**：那些接口当前仍按各自原协议写入/读取旧对象，未自动切换。

## 前置条件与启用

在获准环境按顺序审查并部署 `000070_media_assets`、`000071_media_review_cleanup`、`000072_media_asset_refs`；本模块不会自动执行迁移。部署预约删除及头像回收前还须应用 `000105_media_removal_jobs`；即使不启用 S3，本地头像回收也依赖这次迁移。迁移仅创建新表，不回填头像归属、不添加权限、不提交删除任务。

通过进程环境注入 `MLC_MEDIA_S3_ENDPOINT`、`MLC_MEDIA_S3_REGION`、`MLC_MEDIA_S3_BUCKET`、`MLC_MEDIA_S3_ACCESS_KEY`、`MLC_MEDIA_S3_SECRET_KEY`、`MLC_MEDIA_CLEANUP_S3_ACCESS_KEY`、`MLC_MEDIA_CLEANUP_S3_SECRET_KEY`、`MLC_MEDIA_REVIEW_URL`、`MLC_MEDIA_REVIEW_TOKEN`。上传身份仅需隔离键 PUT/HEAD 和封存键 HEAD；SeaweedFS 的 HEAD 授权等同 `s3:GetObject`。独立清理身份仅授予目标私有桶 `quarantine/`、`sealed/` 的 `s3:DeleteObject`，不授予 PUT/GET；服务端组合两种身份复查与回收。可选只读身份 `MLC_MEDIA_READ_S3_ACCESS_KEY` / `MLC_MEDIA_READ_S3_SECRET_KEY` 专供低敏图片的封存短时 GET 签名；缺少时下载入口失败关闭。所有身份分离，不能复用上传或审核身份。无 S3 端点时仍提供盘点与场景配置。上传申请和完成确认经过签名及 JWT 校验后返回 HTTP 503，旧协议错误码为 `500007`。配置 S3 但缺清理身份或审核器时启动失败。非 debug 环境必须使用 HTTPS。**不要提交真实凭据或带签名 URL**。S3 Gateway 的域名/Host 须与预签名 URL 一致；私有桶禁止匿名读写，签名 Content-Length/Content-Type 及封存条件写入 `If-None-Match` 必须在隔离环境实测。`MLC_MEDIA_REVIEW_URL` 采用现有 IM 审核器的 JSON 协议：它必须真实计算摘要、探测格式、做安全扫描并将文件幂等复制到 `sealed/{asset_id去连字符}`，拒绝覆盖封存键；服务端不能仅回显上传者声明。对审核器的 HTTP 调用沿用 `internal/modules/im/transport` 的既有受信协议客户端，不复用 IM 的业务授权。

## 服务端图片命名

使用共享上传器的头像、视频封面、评论和商城图片采用 `scene/shard/{Base62ID}.{ext}`，分片为 Base62 ID 的 CRC32 模 256（`00` 至 `ff`）。只在写入时按需创建目录。商品衍生图在同目录下共用原图 ID，文件名追加 `_w{实际宽度}.jpg`。历史对象键（含年月格式）保持可读；媒体隔离直传仍使用上面的审核协议。

生成器沿用 `id_generator.worker_id` / `ID_GENERATOR_WORKER_ID`（`0–1023`）；生产环境必填环境变量。多实例须使用不同节点号，重启或回收节点时不得复用已发号的时间区间。目前无跨进程租约或持久化时间高水位。上线前在获准环境审查评论图库的 `000114_image_storage_key_case_sensitive`，并验证上传桶支持带签名的 `If-None-Match: *`。本地存储应使用区分大小写的卷。

## HTTP 接口

| 接口 | 用途 |
| --- | --- |
| `POST /api/v1/media/uploads/init` | JWT，本人申请上传；JSON 必填 `purpose`、`mime_type`、`file_size`、`sha256`、`idempotency_key`，直传授权十分钟。 |
| `POST /api/v1/media/uploads/complete` | JWT，JSON `{ "upload_id": "..." }`；真实长度符合后进入 `processing`，仍不可引用。 |
| `GET /api/v1/media/scenes` | JWT，分页读取已启用场景；支持 `module`、`cursor`、`limit`，无桶、前缀或访问策略。 |
| `GET /api/v1/media/admin/scenes/rules` | 场景读写权限；返回可配置类型的标准 MIME（`mime_type`）、中文展示名（`label`）与字节上限（`max`），编辑时可传 `purpose` 查询该场景的限制。保存时仍提交标准 MIME。 |
| `GET /api/v1/media/admin/scenes/list` / `detail` | 活动管理员和全局 `media:scene:read`；列表支持模块、编码前缀与游标，详情按 `purpose` 点查。 |
| `POST /api/v1/media/admin/scenes/create` / `update` / `delete` | 另需 `media:scene:write`。修改与删除须回传 `config_version`；删除是停用并保留编码，不删除资产。 |
| `GET /api/v1/media/assets/status?asset_id=...` | JWT，查询本人申请元数据和状态。 |
| `GET /api/v1/media/assets/download?asset_id=...` | JWT，仅低敏图片用途的原上传者且 `ready` 可获得 30 秒私有读授权；聊天、实名认证、售后、视频源禁止走此入口，仍须业务鉴权网关。 |
| `GET /api/v1/media/admin/assets/list` | 活动管理员和全局 `media:inventory:read`。支持可选 `kind`（`image`/`video`/`audio`/`file`）和 `purpose`（文件场景编码），两者可分别使用或取交集。`limit` 默认 20、最大 50。返回新旧元数据、游标、本人新资源或本人当前头像标记及是否启用预览/清理；不返回其他人的归属或对象读取地址。 |
| `GET /api/v1/media/admin/assets/preview?asset_id=...` | 另需全局 `media:asset:preview` 和封存读取身份。已审核低敏图片使用 30 秒签名；新模块 `video_source`、`comment_video`、`chat_audio`、`chat_video` 仅当调用者是原上传者、会话为 `ready` 且未绑定业务时可使用 300 秒签名。旧 IM 及已绑定音视频仍不从此入口读取。 |
| `GET /api/v1/media/admin/avatars/preview?avatar_id=...` | 活动管理员，同时具备全局 `media:inventory:read` 与 `media:asset:preview`。`avatar_id` 是 `legacy_avatar` 记录的来源内数字 ID，不是新媒体 UUID。成功返回至多 10 MiB 的 JPEG、PNG、GIF 或 WebP 原始字节，`Cache-Control: no-store`；失败沿用 JSON 错误协议。不返回存储地址，不依赖对象存储。 |
| `GET /api/v1/media/admin/assets/download?asset_id=...` | 另需全局 `media:asset:preview` 和封存读取身份。只为原上传者签发已审核且无业务绑定的 `chat_file`（PDF/ZIP）或 `support_evidence`（PDF）封存附件，返回 `download_url`、`mime_type`、`expires_in`（30 秒）。对象存储以附件方式响应，不开放实名认证文件或旧 IM。 |
| `POST /api/v1/media/admin/assets/delete` | 另需全局 `media:asset:delete` 和清理 worker；JSON `{ "asset_id": "...", "schedule_only": true }`。用途、会话、存储与归属必须一致，允许已绑定的审核通过资产。音视频限本人，普通附件仅限上述下载用途且本人已审核；已解绑的资源仍保留 24 小时保护期。 |
| `POST /api/v1/media/admin/assets/delete/undo` | 权限及资源范围同删除；JSON `{ "asset_id": "...", "undo_until_ms": 1796200000000 }`，截止 Unix 毫秒从删除响应或列表取得。按数据库时间未到期且尚未领取时撤销；过期、已领取或无可撤销申请返回 `409`。 |
| `POST /api/v1/media/admin/legacy-images/delete` / `delete/undo` | 预约须启用隔离 debug 的旧图清理。需全局 `media:inventory:read`、`media:asset:delete`、`mall:merchant:review`、`mall:product:create`。仅本人已完成上传的 M 币、人民币商品或类目图，允许有引用；按 `source` 和数字字符串 `id` 操作。预约可传 `schedule_only: true`，撤销须传 `undo_until_ms`。 |
| `POST /api/v1/media/admin/legacy-im/delete` / `delete/undo` | 预约须启用隔离 debug 的旧 IM 清理。需全局 `media:inventory:read`、`media:asset:delete`。仅本人已封存且直传、审核权限已结束的附件，允许有消息引用；按大写十六进制 `id` 操作。预约可传 `schedule_only: true`，撤销须传 `undo_until_ms`；不授权预览或下载。 |

API Guard 目前只支持固定路径；变更为文档示例中的 `{id}` 路径前，必须一并改造 Guard 并测试动态路径认证。`ready` 需要受信审核器返回与申请一致的 MIME、SHA256、大小、宽高/时长和指定封存键，并由服务器再次 HEAD 校验封存对象长度；真实字节内容的审核责任仍在外部审核器。

### 媒体盘点筛选

- 例如 `GET /api/v1/media/admin/assets/list?kind=image&purpose=user_avatar&cursor=&limit=20`。列表 `scene` 是可传回 `purpose` 的场景编码，响应中旧记录的 `purpose` 保留原值。换种类或场景时须用空游标从首页开始，同一组筛选内将 `next_cursor` 原样回传。只按种类筛选并包含新增来源时传 `purpose=`；省略该参数的旧客户端仍取得原有来源，旧游标仍有效。
- `user_avatar` 同时查询新媒体和 `users` 中已保存的当前头像，不枚举用户换下的旧头像。本人资料头像仍为 `legacy_avatar`，会标记 `owned_by_me: true`；识别到系统本地上传文件时附带 `file_name`，不返回 URL。其他用户不返回这两个字段，外链不返回文件名。`product_main` 同时查询新媒体、M 币和人民币商家图片登记；`category_image` 查询商城类目图片登记。视频与 IM 旧资源按其确定的场景归类。旧记录按各自来源主键倒序，不是跨来源的上传时间排序；未保存的本地选图不会出现在列表。
- 场景与种类在分页前生效。部署场景筛选前，在获准环境应用 `000104_media_inventory_purpose`，先建 `(purpose,asset_id)` 和 `(purpose,media_kind,asset_id)` 索引再部署应用。新增索引会增加资产写入成本；需核对磁盘、建索引期间的写入延迟和复制积压。不回填、迁移或公开旧文件，除独立站内头像预览外，旧记录仍只能看元数据。
- `avatar_preview_available` 与新媒体的 `preview_available` 独立，只表示头像预览入口已注册。点击时按 `users.id` 点查当前引用，只读取 `uploads/ua/{shard}`、历史 `uploads/user` 或 `uploads/ua/{yyyyMM}/{shard}` 下受支持的普通图片；拒绝外链、链接文件和其他上传目录。无头像、文件丢失或不符合要求返回 `404`。新头像在上传归属中登记对象键，已有文件名登记仍按历史路径回收。
- 列表 `reference_status` 为 `referenced`、`unreferenced` 或 `unknown`，只按当前返回页面至多 50 个主键对各自权威关联做有界批查，不从列表返回文件路径、聊天会话或他人的账号。查询失败、无历史登记或无法确认时保留 `unknown`。引用不是预约删除的限制；归属、资源状态和原件位置由写入入口复核。
- 预约返回 `status: "deleting"`。列表 `deletion_pending: true` 独立于原 `status`，期间可继续使用媒体，`undo_until_ms` 为尚可撤销时的截止。旧来源撤销成功返回 `status: "restored"`；新媒体返回实际 `ready` 或 `failed`。新版客户端预约传 `schedule_only: true` 使旧服务拒绝请求，避免滚动期间调到旧同步接口；旧客户端不认识预约响应，应先升级全部后端后再启用新版 UI。

发布管理操作前须应用 `000089_media_admin_actions`；本次不改变 IAM。预约和审计同事务提交，重复提交不延长窗口。到期后后台先按主键删除资产登记并提交回收任务的新阶段，再访问原存储；物理清理失败有退避并保留原件定位，不能恢复资产登记或撤销。业务主表、已有引用、上传会话终态和审计保留；涉及的业务位置在原媒体丢失后显示占位或不可用。新媒体仅启用 S3 才挂载管理预览、下载和删除；该隔离桶须按现有无版本物理删除契约配置。已签 URL 与浏览器缓存不能即时撤销。

部署前应处理旧版已入队的管理任务，避免旧节点继续以文件优先语义执行；代码仍可读取和撤销旧版尚未领取的请求，不自动转换历史任务。自动过期继续保留原 `deleted` 标记流程，并避开已预约资产。

### 旧资源定点清理边界

- 盘点中的当前头像来自 `users.avatar_url`，不是独立资产行，所以仍为只读。头像上传先保存新文件，再短事务更新资料和上传归属，并提交上一份已登记原件的回收任务；此自动回收不同于管理预约，不另设 15 分钟。worker 仅删除上一份服务端登记且不再作为本人当前头像的站内普通文件。历史或手工填入的 URL 不是归属证据，首次登记不接管它们。禁止遍历文件名或按时间猜测历史原图归属。
- 旧视频的分 P、原件及派生文件没有已授权的盘点清理链路，仍只读，不删除文件或稿件。
- `MLC_MEDIA_LEGACY_LOCAL_IMAGE_CLEANUP=true` 只用于已确认 `uploads` 与原上传者使用同一份实际数据的单节点 debug 本地存储。`MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP=true` 要求独立非版本 S3 商城桶及限定商城图片前缀的 `MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP_ACCESS_KEY` / `MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP_SECRET_KEY`。到期只删除登记，商品、属性及类目数据保留；普通商城删除入口不允许绕过正在生效的预约。启用前应确保没有可走旧同步删除的二进制。
- `MLC_MEDIA_LEGACY_IM_CLEANUP=true` 只用于 IM 与新媒体分别使用独立桶的隔离 debug。`MLC_MEDIA_LEGACY_IM_CLEANUP_ACCESS_KEY` / `MLC_MEDIA_LEGACY_IM_CLEANUP_SECRET_KEY` 专用于旧 IM 桶版本检查、定向删除和确证两个对象不存在，不复用上传或审核身份。启用版本控制、403 或网络故障时不会报告文件已清理；对象任务保留供恢复。只删除 `im_private_attachment`，不删除消息及关联。
- 两类旧资源管理清理保持默认关闭。原存储范围必须仍可用；本地任务仅同主机和上传目录领取，部署更换本地卷、主机或桶之前须排空或另行处置任务。未配置的存储不会被另一个 worker 当成文件不存在。

## 事务与后台

### 文件场景配置

- 发布前应用 `000091_media_scenes`，种入原文件管理页的十个选项，沿用其 MIME 和大小（视频源 50 MiB、客服凭证 20 MiB）。应用后它们对新 `init` 生效；其他既有后端用途保留原规则。未配置对象存储时仍可查询和管理场景，不能上传。
- 自定义编码使用 `custom_` 前缀、最多 32 字符，不得更名或复用。只有名称、允许 MIME、大小与启用状态可修改，且受审核器硬上限约束。配置写入带版本比较和审计；查询用有界主键游标。无进程或 Redis 缓存，新查询读取 MySQL 当前数据。
- 禁用或删除拒绝后续新申请，不撤销已签发的直传地址；已开始的会话仍可完成和审核。场景不赋予新的预览、下载或业务绑定权限。
- Bucket、Prefix、可见性与保护期仅保存受控规划。现有文件及新上传仍走原隔离桶与审核封存键；不迁移对象、不自动公开、不改变现有清理任务。正式启用多桶发布、分片上传或场景级回收另行设计验收。

- 审核使用行级 `SKIP LOCKED` 与 330 秒租约。失败有退避，最多 12 次；过期会话不进入 ready。新建资源无业务引用时，超过 24 小时进入回收；引用后标记 `attached`，最后一个引用解除后再保留 24 小时。
- 内部 `HGReplaceReferenceTx` / `HGDetachReferenceTx` **不是通用公网 API**：必须由具体业务服务在同一 MySQL 事务内先核验主体、租户、业务行和版本，再绑定 `ready` 资源或解除引用；跨数据库实例不得假装原子性。允许用已终结会话的归属解绑已删除的旧引用，不允许新绑定该资源。
- 过期扫描先把资源标为 `deleting`，同一事务写入隔离对象与可能存在的封存对象两件删除任务；后台租约领取后才执行 S3 Delete，失败最多 12 次并停留待人工处置。每 Pod 的审核、过期、删除和修复各有一个固定 worker，默认每秒各处理至多一件；**这不是亿级对象容量配置**。需要基于真实到期量、S3 延迟和索引执行计划评估分片、批量及扩容。`/readyz` 报告后台错误，但不能替代审核器或 SeaweedFS 故障演练。
- 预约及旧头像回收另有一个固定 worker，按 `(storage_scope, execute_after, job_id)` 用 `SKIP LOCKED` 单行领取，60 秒租约，回写 CAS；失败退避至多一小时，任务不丢弃。每 Pod 每秒最多推进一个阶段；部署需观察按存储分组的积压、最早就绪时间及 `removal` 后台日志。回退应先停新预约并排空待处理任务；有失败任务时保留 `000105` 的表，不用 down 清理现场。
- S3 签名在过期前可能继续有效，不能用短期链接实现即时撤销；涉及 IM 私有下载或高敏感材料，必须继续使用会话鉴权代理/可撤销凭据。审核通过前禁止开放 CDN；审核后的公开分发仍须独立配置内容策略、CDN 缓存及回源 ACL。

## 上线剩余条件

本机显式集成测试 `SERVER_ENV=debug MLC_MEDIA_DEBUG_INTEGRATION=1 go test ./internal/modules/media -run '^TestHGDebug(DeletePermissions|MediaLifecycle)$' -v -count=1` 会先用审核器只读身份 HEAD 验证随机新键不存在，再用独立清理身份分别删除**不存在**的 `quarantine/` 和 `sealed/` 键，两个权限均确认后才生成图片、写入隔离桶和数据库、调用真实审核器、尝试拒绝条件覆盖、比对封存字节，并通过持久删除任务删除与复查。2026-11-13 已获准在本机 SeaweedFS 4.51 静态配置追加仅允许目标两类键 `s3:DeleteObject` 的独立身份，SIGHUP 热重载后空键删除通过、封存 PUT 明确被拒；没有修改旧 IM 身份。**真实生命周期两次停在 `HGInit` 创建会话/签名返回阶段，未上传图片、未调用审核器；每次唯一测试记录已在明确开启 `MLC_MEDIA_DEBUG_RECOVER=1` 的恢复测试中，通过持久删除任务清理并核对新对象键不存在。** 不能据此声称完成封存/真实对象删除验收。

注意：本机审核器与旧 IM 共用 `im-private` 桶，S3 策略在相同 `quarantine/`、`sealed/` 前缀上无法区分新旧对象。worker 在应用层校验资源 UUID 和持久任务归属，但测试身份一旦泄漏仍有删除同前缀旧 IM 对象的潜在权限；生产不能把这套 debug 共桶配置直接当作最终最小权限方案，应改为新模块独立桶/审核器身份并验证隔离。

可信审核/不可变封存、真实对象删除、SeaweedFS 故障恢复及容量压测均未完成验收；`HGInit` 返回 `*errors.errorString` 的原因尚待定位，不能重复试跑或跳过清理验证。数据库 DDL 只在上述 debug 库验证，不能推广到其他环境。**不得仅凭编译、单元测试或本地签名测试宣称可切流。** 业务切流与全量离线迁移按 `HG_MIGRATION_ROLLOUT.md` 执行前必须再次核对业务权威归属和目标环境。
