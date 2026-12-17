# 扫描工作台接入与验收

对应 `MLC-Scan-TechSpec.md`、`MLC-Scan-Tasks.md` 与设计包 `MLC-Scan-OpenAPI.json` 1.0。

## T00：项目接入事实

| 范围 | 核对结果 |
| --- | --- |
| Web 构建 | 项目用 JavaScript/JSX，锁文件为 React 19.1.1、Vite 7.1.5。Node 以 `.nvmrc` 为准。现有构建未集成 OpenCV.js、PDF.js 或扫描离线包；参考包只提供几何和分享示例。 |
| Web 路由 | 主入口挂载 `HGIAMAccessProvider` 和鉴权路由。个人中心「即时通信」之后新增「工具 → 扫描」，直接打开独立 `/scan/`。扫描页使用本机账号标识区分草稿，不等待 API。 |
| Web 部署 | `vite build` 同时输出主站与 `scan/index.html`。静态服务须优先为 `/scan/` 提供该文件；不要把它回退到主站 HTML。`/scan/hg_scan_sw.js` 仅控制本站 `/scan/`。脚本和资源应按原字节部署，构建清单使用 SHA-256 和实际字节数校验。 |
| Go 与媒体 | 项目 Go 模块声明 1.24.1；本轮用 Go 1.26.4。主服务使用 `RouteSpec`、API Guard、JWT 和现有业务信封。媒体短时签名和后台审核不能直接承担短期扫描删除；扫描适配器复用项目已有的 AWS SDK，使用独立 SeaweedFS 桶及分开的 PUT、GET、DELETE 身份。 |
| MySQL 与 CI | 增量迁移为 `000117_document_scan`，适用于 MySQL 8/InnoDB。应用根入口用 `-tags production`。现行错误码 CI 校验旧字典兼容；扫描没有占用新业务码，也没有启动现有外部服务验收。 |
| 样本授权 | 本轮仅使用在测试中生成的模拟试卷、JPEG/PNG/WebP、合成 EXIF 方向标识、伪装文件和模拟相机帧。未取得可用于真机保真盲评的个人或第三方文档授权。 |

## T01–T12 实施状态

| 任务 | 已实现、已验证与待验收边界 |
| --- | --- |
| T01 | 以方向归一后的像素中心保存四角，维护单调修订并校验自主裁切几何。Node 验证 contain/cover、变换不可逆、镜像、自相交及 A4 点数；Chrome 验证合成 EXIF 1–8 的方向归一尺寸。 |
| T02 | JPEG、PNG、静态 WebP 使用字节探测与浏览器解码；动图及不受支持的格式单独提示。HEIF/AVIF 有受限的格式探测与系统解码尝试，未验证设备样本。PDF 可直接准备原件并交给浏览器查看、分享或下载，尚未接入 PDF.js 的本地选页、混排编辑和密码处理。 |
| T03 | IndexedDB 原子保存原件、页序、撤销历史；旧标签按版本拒绝覆盖。Vite 生成仅扫描资源的离线清单，安装通过校验并在浏览器用 Worker 自检后登记构建。Chrome 已验证错误 SHA-256 的更新被拒绝、禁用 HTTP 缓存并阻断静态服务后可重新打开扫描页及恢复草稿。存储配额注入和 iPhone 主屏幕需真机验收。 |
| T04 | 摄像头由本人启动，支持切换镜头、视频帧回退、取景提示和静态图重新检测；切后台释放轨道。Chrome 已用模拟摄像头离线拍摄和保存，真实镜头、静态 ImageCapture、自动快门尚未验收。自动快门缺省关闭。 |
| T05–T06 | 主工作区支持四角及边拖动、放大镜、旋转、原图对比、高清局部及撤销重做。串行 Dedicated Worker 提供浏览器原生透视和保守的纸底校正，彩色批注优先保护。未引入 OpenCV.js/WASM；反光、阴影、高分辨率峰值和内容保真未完成代表性验证。 |
| T07 | 可从原件导出 JPEG/PNG 和多页 PDF，手机使用先准备再点击的文件分享，桌面可下载。Chrome 离线恢复并导出五页；PDFKit 能逐页解码。iPhone 保存到「照片」、通过「信息」发送及 Android、Windows/Safari 实机结果尚无，A01–A12 未整体通过。 |
| T08 | 六条 API 的模块绑定、私有对象适配器、上传摘要、任务幂等、本人归属、迁移和清理队列已实现。以模块测试与 MySQL 替身验证相关分支。尚未接到主服务运行入口，未在真实或隔离 MySQL/SeaweedFS 执行迁移往返。 |
| T09 | 已提供持久队列领取、租约心跳、按租约提交、有限重试、过期撤销和物理清理接口。旧租约提交无法释放暂存对象的清理任务，已有 SQL 替身测试。GoCV、隔离编解码进程及可信调度器还未接入。 |
| T10–T12 | Web 云端同意与结果对比、扩展解码包、OCR、端到端云端验收、盲评、压测和灰度均待接入或验收。 |

## 后端契约和关闭边界

- 模块 `HGNewScanModule` 复用 `RouteSpec` 生成目录；路径参数匹配之后，仍按实际模块内路径执行既有 API Guard 和 JWT。六条路径见 `HGScanRouteCatalog()`。输入上传使用 `application/octet-stream`、`X-Content-SHA256`；作业提交使用 `application/json`、`Idempotency-Key`。
- 设计包的 JSON 信封按项目约定映射：缺省 `code/message/result/tid/timestamp`；客户端用 `Accept: application/vnd.mlc.v2+json` 协商 `code/error/message/data/trace_id`。不存在与跨账号资源返回相同的 404。同键异参用 `COMMON_IDEMPOTENCY_CONFLICT`，结果未准备好用 `COMMON_CONFLICT`，已撤销或到期用 `COMMON_GONE`，摘要或四角不可用用 `COMMON_UNPROCESSABLE`，任务内部错误用对象中的 `errorKey`。成功下载返回私有二进制、实际 MIME、实体长度和 `X-Content-SHA256`。
- 上传每个输入最多 40 MiB，每个作业至多 30 页、不同输入总计 150 MiB，图像尺寸在请求参数层有限制，真正解码限制必须由隔离引擎再执行。现有代码每 API 进程同时接受至多 2 个上传、4 个结果流；每原件至多关联 64 个任务。没有吞吐容量结论。
- 对象写前登记补偿，写完才事务提交可见元数据。撤销访问和登记清理同事务完成，租约失效后不能发布结果。保留墓碑进行幂等，不把逻辑撤销等同于已抹除存储备份；发放或已开始的下载不能远程撤回。
- 主入口当前不注册扫描模块，也没有通过开关启用云端的捷径。接入时需要具备已验证的私有桶与生命周期、授权与每用户配额策略、可信独立 Worker 以及隔离的迁移和故障演练。Go API 不承担原生解码。

## 验证及回退说明

- Web：在 `MLC_React` 可运行 `node --test src/modules/pages/personal_center/hg_scan/hg_scan_core.test.js src/api/hg_api_url.test.js`、对本次修改文件运行 ESLint，并用 `npm run build:release` 构建。浏览器验收使用构建产物的独立本机 HTTP 回环地址，关闭缓存并断开静态服务；本机模拟并不代表真机系统分享。
- Go：`go test -tags production ./internal/modules/document_scan ./internal/pkg/hg_router ./internal/pkg/middleware ./internal/response/... ./migrations`、扫描模块 `-race` 和生产入口构建均通过。根包两项 IM 测试（私有上传签名、通话令牌复核）失败，排除本次唯一进入根包依赖的新增 SQL 文件后仍复现。真实数据库、对象存储与原生 Worker 需独立验收。
- 最小真机复测：首次联网打开 `/scan/` 并准备离线，在同一入口重开；飞行模式拍 5 页、排序、重开草稿并生成 A4 PDF。分享取消后再次发起；本人在照片中核对方向、分辨率、纸边和内容，在获准的测试收件账号核对是否收到真实 PDF。iOS 17.6.1、18.5、Android Chrome、Windows Chrome/Edge、macOS Safari 及受限内置浏览器均未完成该项。
- Web 停止新入口可构建 `VITE_SCAN_LOCAL=false`，离线已缓存的旧页面可能继续可用直至更新。弃用前先允许用户导出本机原件；不要以清站点数据代替回退。MySQL 先停新接入与计算，保留清理至队列排空再回退。`000117_document_scan.down.sql` 删除扫描专用表，只有确认不存在待清理对象及有效作业后才能演练，不能替代对象回收。
