# 扫描工作台接入与验收

对应 `MLC-Scan-TechSpec.md`、`MLC-Scan-Tasks.md`、`MLC-Scan-OpenAPI.json` 1.0。以下区分功能实现、隔离环境实测和发布门槛。

## T00：接入方式与版本

- `MLC_React` 的个人中心「即时通信」之后入口为「工具 → 扫描」。`/scan/` 是独立 Vite 入口，不参与主站的登录启动链；当前账号只用于划分 IndexedDB 草稿。安装基础离线包后，同一入口可免登录、断网使用。
- Web 锁定 OpenCV.js `4.12.0-release.1`、PDF.js `5.4.624`、pdf-lib `1.17.1`。同源、校验长度与 SHA-256 的清单覆盖 Worker、WASM、CMap、字体及许可证。基线 release 构建 `d5d96f94148c195035f8` 的基础包为 215 项、17,543,912 字节，未分发可选解码器。HEIF/AVIF 与 TIFF 分别安装和自检：HEIC 使用 `libheif-js 1.23.7`，AVIF 用浏览器解码，TIFF 用 `UTIF 3.1.0`。HEIF 的 LGPL 分发、对应源码及 HEVC 专利条件仍须在发布前审查。
- Go API 和 `cmd/hg_scan_dispatcher` 无需 CGO。独立 `cmd/hg_scan_vision` 使用 GoCV `0.42.0` / OpenCV `4.12.0`；原生隔离镜像见 `deployments/scan/Dockerfile`。本机 arm64 构建自检报告 Poppler `25.03.0-5+deb13u4`、libheif `1.23.7-2~deb13u1`、Tesseract `5.5.0-1+b1`，简体中文及英文语言包 `4.1.0-2`；验收镜像 ID 为 `sha256:38530bac5fcc3b5b751c7bc427b9ea00ad32ce3953f83b2d3ebe13f80f255c98`。
- 使用 `RouteSpec`、API Gateway、公共请求签名、JWT 会话和 IAM，私有对象走已有 AWS S3 SDK。迁移为 `000117_document_scan`、`000118_scan_runtime` 和 `000119_scan_permissions`。未对项目现有 debug、pre、prod 数据库执行迁移。
- 本轮样张是程序生成的色板、试卷、文字 PDF、相机替身和不含个人信息的中英混合页。未取得盲评样本、真机系统分享或真实收件人授权。

## T01–T12 实施证据

| 任务 | 实现与实测 | 发布前尚缺的证据 |
| --- | --- | --- |
| T01 | 像素中心坐标、变换逆映射、四角验证和页面修订。Node 覆盖 contain/cover、缩放、旋转、镜像和自相交；Chrome 合成 EXIF 1–8 方向验证。 | 真机转屏、缩放、镜头视场切换的 ≤1 px 误差。 |
| T02 | Chrome 解码 JPEG、PNG、静态 WebP。PDF.js 离线预览、选择第 2 页转图、pdf-lib 混排；导出提取仍可读三页原生文字。实测加密、签名及表单附件 PDF 仅预览并原样导出；有文件头尾但无页面结构的损坏 PDF 被拒。 | 实际业务签名样本、HDR/广色域与更多 HEIF/TIFF 编码变体。 |
| T03 | Chrome 159/macOS 14.4.1：拒绝错误 SHA-256 的新版，关页、禁用 HTTP 缓存和阻断网络后冷开，恢复五页顺序并导出；验证跨标签冲突与身份切换隔离。在 IndexedDB 提交处注入配额异常，旧稿未覆盖，新页仍在内存。`scan-web-v1` 可拒绝迁移，确认后另存 `scan-web-v2` 并保留页序和历史。 | 操作系统清退、实际站点配额耗尽以及 iPhone 主屏幕入口。 |
| T04 | 摄像头由本人启动，有视频降级、后置优先、切镜/退后台释放、拍摄后重检；Chrome 注入相机拒绝/占用，模拟相机断网拍摄，在无 `ImageCapture` 时验证视频帧降级与落盘。 | 真机相机权限、USB、ImageCapture、受限浏览器及自动快门门槛。 |
| T05–T06 | OpenCV.js Worker 做轮廓检测和透视矫正；手动四角、放大镜、原图对比、高清核对、撤销重做；前后端保守校正亮度并保护深色和彩色笔迹。 | 白纸白桌、反光、遮角、低对比关键笔迹和颜色误差的锁定集；未取得可发布的画质结论。 |
| T07 | Chrome 冷启动恢复原序并实际导出五页；A4 横向 PDF 为 `841.89 × 595.28 pt`。移动端先生成再分享，系统取消保留本机成品。 | 真机照片、信息附件、飞行模式、iOS/Android/Windows 兼容矩阵。 |
| T08 | MySQL 8.0.44、SeaweedFS 4.51、Redis 7.4.2 隔离实测：6 条动态路由、JWT/IAM、摘要、归属、重放/冲突和回收。TLS 桶拒绝匿名，三套凭据分别验证动作限制。空夹具执行 117–119 up/down，扫描表 `6 → 0`、新增权限 `3 → 0`。 | 未对真实配置、数据量、生产网关和备份回收进行演练。 |
| T09 | 无网络、只读根、非 root 的 arm64 容器实测七种 MIME 的 `inspect` 和选中页 `convert`；十页 TIFF、三页 PDF 完整枚举，尺寸冲突返回失败。真实 MySQL 复验并发领取、过期换租约、旧心跳及删除后迟到提交被拒。一张 1200×800 合成中英彩色页以全幅、彩色文档强度 0.80 输出 PNG，Chrome 与 GoCV 解码后逐像素 RGB 一致。 | AMD64 镜像实测、目标负载下的回收、复杂裁切及代表性样本的跨引擎偏差。 |
| T10 | Chrome 到真实隔离 Go、MySQL、SeaweedFS、GoCV：确认前无上传，重联不自动重传，较早修订只显示候选，明确删除后重联自动提交撤销。断网实测 TIFF 扩展枚举十页只转换所选两页，以及 HEIC/AVIF 单主图转换。 | 更多设备兼容与扩展格式压力、分发许可审查。 |
| T11 | 实测双页可搜索 PDF、中英文本及复制顺序。合成原图与 OCR PDF 内嵌图的 RGB 帧摘要相同；`pdftotext -bbox` 可读取文字框。Chrome 实测 A4 小图 OCR 失败后，由本人点击复用已上传的副本生成普通 PDF，未再上传。 | 库外样本的 CER、表格、手写、公式与低置信度分布。 |
| T12 | 隔离单 Worker 样张运行 17 次，混合探测、转换、渲染、OCR 的 P50 为 233 ms、P95 为 840 ms（含容器启动）。4032×3024 合成 JPEG、试卷配方、每轮 5 页 A4 PDF，共 20 轮：单容器 P50 1.175 s、P95 1.465 s，最大内存峰值 90 MiB；Chrome 离线 P50 1.758 s、P95 1.986 s。Chrome 同样分辨率单页 JPEG 8 次 P95 536 ms，预览调整 5 次 P95 307 ms（均含界面观察开销）。实测超边长拒绝、强制中止后回收容器、关闭接收仍可查可撤销。调度器记录固定错误类别、处理时延、重试以及队列/回收滞留时间。 | 目标手机和生产配置下的内存峰值、混合容量、实机分享、授权盲评和正式灰度。合成数据不代表生产容量。 |

双调度器另接收 10 个同时提交的合成作业：PDF 探测、TIFF/AVIF 转图、PNG 增强和双页 OCR。10 项均校验并下载成功，入队 P95 61 ms，从提交至校验结果 P50 1.806 s、P95 2.997 s；撤销输入后 10 项下载均返回 410。该记录包含隔离夹具已有排队项，网关生产部署和容量另验。

## A01–A16 验收记录

Web 样本在 32 GiB 的 Apple Silicon Mac（Mac14,9、macOS 14.4.1）上，用独立 Chrome 159 档案、回环静态服务执行；断网测试禁用 HTTP 缓存并阻断静态服务或使用 Chrome 离线模式。云端测试使用隔离数据库、TLS 对象存储和真实 OCI 引擎。以下是实测覆盖及未测项：

| 场景 | 实测 | 未测 |
| --- | --- | --- |
| A01 首次离线、准备后重开 | 无缓存时无法打开；联网准备后，断网关页冷开，导入、模拟相机、编辑、恢复草稿和生成 PDF 均成功；扫描资源未访问第三方，未请求业务 API。 | iPhone 飞行模式、主屏幕入口。 |
| A02 图片存入照片 | 桌面真实解码及本机 JPEG/PNG 文件出口；文件分享入口验证“系统接管”与“取消”状态。 | iPhone 相册落盘、方向、裁切与页脚核对。 |
| A03 五页重排与分享 | Chrome 实际恢复重排后的五页并导出，PDF 解析确认五页；Node 验证 File 交给系统及取消后保留文件。 | 离线连拍五页后的真机分享取消、重试和经授权的“信息”附件。 |
| A04 相机和分享降级 | Chrome 注入拒绝/占用、移除 `ImageCapture` 后仍可用模拟视频帧拍摄，Node 检查系统分享决策。 | 真机权限、占用、USB、系统批量分享与受限浏览器行为。 |
| A05 坐标与视场 | Node 检查 contain、cover、缩放、旋转、镜像和非法四角；Chrome 解码 EXIF 1–8 的实际尺寸。 | 拖动中真机转屏、外接镜头切换、现场 ≤1 px。 |
| A06 取景误检 | 合成亮纸与平亮背景可区分，Chrome 可手动应用候选、保留全幅并核对高清局部。 | 白桌、反光、失焦、遮角、自动快门连拍的代表性现场。 |
| A07 细线和彩色笔迹 | 合成试卷、有色批注与局部高清处理路径已跑通。 | 真实低对比铅笔、印章、公式、颜色误差及 200% 盲评。 |
| A08 照片及颜色 | 合成含 GPS 的照片 JPEG 离线导出保持原尺寸，ImageIO 验证定位元数据已移除；原貌 PNG 导出保留透明像素和对应色块 RGB。 | 广色域/HDR、相纸与肤色的代表性样本。 |
| A09 批量导入、键盘 | Chrome 拖入 20 项，保留 18 项（含重复页），损坏、超尺寸分别提示；验证自然排序、方向键按 1 源像素微调、JPEG/PNG 文件名及尺寸。 | USB 摄像头实拍。 |
| A10 原生、扫描及复杂 PDF | 离线保留原生文字，选择第 2 页转图，混排 12 页；正确和错误口令、签名、表单附件、损坏文件均已实测。Poppler 核验合成文件的签名有效，浏览器原件导出逐字节一致。 | 业务复杂 PDF 样本。 |
| A11 草稿与升级失败 | 注入 `QuotaExceededError`、跨标签冲突、换账号、校验错误更新、旧引擎稿拒绝或另存均已复验。另在 iPhone 模拟器复现 WebKit 重开后原件索引读取为零字节，改为同一事务按主键读取后可恢复并导出五页。 | 真机系统强退、实际配额耗尽。 |
| A12 导出版本与纸型 | Chrome 连续改变滤镜 5 次只显示新预览；导出中重排取消旧结果，撤销/重做有效；20 轮五页 A4 实际导出，验证 `841.89 × 595.28 pt`，另验证 JPEG/PNG 字节。 | 目标设备上的 12 MP 资源峰值和实际低内存分卷。 |
| A13 幂等与租约 | 同键同参复用、异参 409；真实 MySQL 并发领取只有一人成功，租约过期后更换、旧心跳拒绝、删除后的迟到提交拒绝。单独终止转换容器后无容器遗留。 | 目标平台下的长时间故障演练。 |
| A14 账号与回收 | JWT、IAM、跨账号输入及作业访问、撤销和真实 S3 物理删除已实测；独立桶匿名拒绝。 | 实际生产逆向代理、对象生命周期和备份配置。 |
| A15 格式、上限与超时 | 七种 MIME 原生探测和转换；Chrome 断网验证十页 TIFF 只导入所选两页、HEIC/AVIF 主图；错误摘要、假扩展、动图和超边长均有负例。真实 PDF 隔离转换注入 20 ms 预算时无结果、无容器遗留，恢复预算后同一第 5 页转图成功。 | 代表性 TIFF 压缩与按实际作业预算触发复杂 PDF 超时。 |
| A16 离线重联 | 真实 Chrome → 签名 Go API：确认前零上传，重联不重传，旧修订只显示候选，离线明确删除后重联提交，草稿继续可用。 | 上线环境下的 CDN、会话失效及重连组合。 |

macOS Safari 17.4.1 因系统未启用远程自动化，未能创建 WebDriver 会话。现有 iPhone 均显示不可用，iOS 17.6.1、18.5、当前 Safari、主屏幕、照片与信息均未完成真机验收；Android Chrome、Windows Chrome/Edge 和受限内置浏览器同样缺运行环境。合成样本未用于竞品盲评或准确性结论。P2 的书页展平、离线 OCR、Office/OFD 和实体扫描仪按独立能力验收。

## 发布阻塞

- 2026-12-17 查询 [OSV](https://osv.dev/) 中的本次 Web 直接依赖及选定转依赖、GoCV 和 Debian 运行时版本；Debian 的 [Poppler](https://security-tracker.debian.org/tracker/source-package/poppler)（如 `CVE-2026-107705`）和 [Tesseract](https://security-tracker.debian.org/tracker/source-package/tesseract)（如 `CVE-2026-119338`）仍有条目将当前 trixie 版本列为受影响。镜像仅用于隔离验收；保持云端及 OCR 开关关闭，取得经审查的运行时版本后重新构建并复验。包名级查询不覆盖 WASM 或镜像中的所有传递库。
- 真机验收、HEIF 分发许可核对、授权样本盲评及目标部署环境压测尚未签收。功能实现和本机样张通过不构成灰度批准。

## 本地构建与隔离复验

1. `MLC_React` 中执行 `node --test src/modules/pages/personal_center/hg_scan/hg_scan_core.test.js src/api/hg_api_url.test.js`、本次路径 ESLint、`npm run build:pre` 或 `npm run build:release`。本轮构建机实际为 Node 24.7.0、Vite 7.1.5，未改项目 `.nvmrc`。用本机回环静态服务提供构建产物，须正确提供 `.mjs` 和 `.wasm` 的 MIME。先安装 `/scan/` 离线包，再阻断静态服务或切飞行模式，冷开并测试导入、选页、草稿和导出；用 PDF 解析器核对实际页数、纸型及文字。安装扩展时检查基础包未提前下载扩展字节。
2. `MLC_GO` 中执行 `go test -tags production ./internal/modules/document_scan/... ./internal/pkg/hg_router ./internal/pkg/middleware ./internal/pkg/config ./internal/pkg/permission ./internal/response/... ./migrations`、`go test -race ./internal/modules/document_scan/...` 和 `CGO_ENABLED=0 go build -tags production -o <临时路径> .`。根包 `go test -tags production .` 有既有私有上传签名和通话令牌复核两项 IM 失败。
3. `docker build -f deployments/scan/Dockerfile -t mlc-scan-vision:local .`，再以 `docker run --rm --network=none --read-only --cap-drop=ALL mlc-scan-vision:local probe` 核对版本与实际编解码/OCR 声明。保留镜像摘要与依赖清单，调度器只接受本地已就绪的 OCI 摘要。在隔离库回环网关上使用程序生成的文档，按 `PUT → POST → GET → GET result → DELETE` 验证字节和摘要、对照第二账号与无权限账号。删除原件后关联任务不能下载；另查独立测试桶确认物理删除。
4. 真机验收需连上目标设备：从主屏幕入口准备后进入飞行模式，拍摄五页、排序、关页重开并导出 A4 PDF。取消后再分享；本人分别在「照片」核对像素与方向、在获准收件账号核对收到的是可打开的 PDF 文件。记录设备、版本、构建、是否冷启动和样本类别。

## OpenCV 增量：CV01–CV08

按 `docs/29_1文件扫描.md` 第十二节及 `MLC-Scan-OpenCV-Integration-TechSpec.md` 实施。两端继续使用已验证的 OpenCV `4.12.0` 配对，既有六条路由、私有桶、事务与租约机制均复用。

| 原有调用链 | 当前实现 |
| --- | --- |
| 取景 → 检测 → 画框 | `MLC_React/src/components/hg_scan/hg_scan_capture.jsx` 采长边 ≤800 px 的取景帧，通过 transfer list 发送 RGBA；`hg_scan_opencv.js` 在 Worker 内做双阈 Canny、闭运算、轮廓拟合和四边内外证据评分。候选会合并和检查歧义；正文清晰度、反光、距离和 650 ms 稳定窗口仅决定提示及可选自动快门。 |
| 静态照片 → 四角 → 裁切 | 导入对经浏览器方向归一的原件独立检测（长边 ≤1400 px）。重新识别只给候选；四角、源像素方向键、放大镜及双指缩放复用原来的归一坐标。OpenCV 将透视和旋转合为一次重采样；无法初始化时提供明确的基础模式。 |
| 滤镜 → 预览/对照 | `hg_scan_enhance.js` 根据实际像素估计有限光照增益，保护彩色及暗色笔迹；提供单独的清晰度、亮度和对比度，灰度及黑白用 OpenCV 真实处理。预览按修订合并，滑动时使用较小预览，结束后重做；矫正原貌和增强共享几何，“拍摄原图”另行查看。 |
| 导出 → 实际像素 | `hg_scan_page.jsx` 锁定页序、修订和原件，逐页重采样；标准纸型按 PPI 等比封顶，不放大或拉伸小票。PDF 原生页仍按原规则保留。桌面可生成 JPEG 批量 ZIP，移动端保留相册、系统分享和长按预览。 |
| Go job → 隔离 OpenCV → 私有结果 | API 规范化配方后用原有作业 JSON 和请求摘要入队。`cmd/hg_scan_vision/hg_scan_enhance.go` 标准配方与 Web 对齐；专业模式在更高分辨率和两种尺度估计背景。可信调度器按实测能力领取并验证结果，原有隔离、取消、到期及回收逻辑仍生效。 |

| 任务 | 本轮证据 |
| --- | --- |
| CV01 固定工件与自检 | Chrome 159 与原生 arm64 验证四个色标的透视旋转、灰阶和实际二值像素。标准发布清单 `02773ef1bebbecdf7129` 含 216 项、17,577,812 字节，逐项核对长度与 SHA-256，未含可选编解码包。Worker SHA-256 `757cb869d07c30bd33f47a90a5c7b9eb9841f9ca85ffa1a455e8e51c2dbb65e0`，内嵌 OpenCV WASM SHA-256 `8e7b0a2f1fa7e2c319b249ccc121a69bf0cd5e415b7927abca0e961ccd5f4000`。Go 的运行时 `probe` 实际报告 GoCV `0.42.0`、OpenCV `4.12.0`、两种配方。 |
| CV02 检测与取景 | 合成暗底和浅底纸在 WASM 上检测，左上角与真值误差 ≤1 px，平亮背景与闭合页内表格均无候选。Chrome 验证重新识别、显式应用、方向键和模拟相机静态重检。隔离打开自动快门开关后，离线合成视频验证控件默认关闭、纸张移动时不触发、稳定至少 650 ms 后只拍一页；真实反光、超广角、遮挡和自动快门仍需机型标定。 |
| CV03 几何与纸型 | Web/原生色标验证旋转顺序；Chrome 与原生实际输出 PDF 的 A4 横页 `841.89 × 595.28 pt`，支持 A5、B5、Letter、原比例与自定义纸型。 |
| CV04 配方及像素 | WASM/GoCV 的合成试卷保留红笔点与阴影中的 1 px 铅笔线。另用 1200×800 同一无损合成页、标准文档配方复验：原样张与处理结果有 13,150 个像素变化；Web 与 GoCV 的 960,000 个 RGB 像素全相同（MAE 0、整幅亮度 SSIM 1.0）。该结果仅覆盖这张样张；真实公式、铅笔、肤色和复杂阴影未取得代表性样本。 |
| CV05 离线、编辑与导出 | Chrome 冷开恢复五页并导出、20 项混合拖入、同坐标对比、按选页应用、拖动排序和三张 JPEG ZIP（`unzip -t`）。注入 Worker 不可用时，基础裁剪仍能导出，滤镜不产出假结果。iPhone 15 模拟器的 Safari/iOS 17.4 顶层页用五张合成图验证 OpenCV、裁剪/增强、阻断静态资源后重开、恢复草稿和实际五页 PDF，无业务请求；为此修复了 WebKit 索引返回零字节 File 的恢复问题。该验证不覆盖真机相机、主屏幕入口或系统分享。 |
| CV06 云端合约 | Linux arm64 以新版二进制和现有隔离运行层构建临时镜像 `sha256:4ca59e63ea90bf518b84306a034792149b8e5bf7fb3af497cb3821acdd2d47ed`。通过六个签名路由、MySQL 8.0.44、Redis 会话、IAM 和 TLS SeaweedFS 4.51 验证旧镜像单独就绪仍拒绝新版、两种镜像并行领取、标准/专业配方实际改变像素、同键重放和异参冲突、跨账号、摘要、撤销及清理。复验租约更换、旧心跳拒绝、撤销后的迟到结果禁止发布。 |
| CV07 候选对比与回退 | Chrome → 签名 Go API → 隔离 GoCV 实测：用户确认前无上传、专业候选与提交时的本机结果共用坐标、断网重联不再上传、迟到候选不改草稿、显式清除可在重联后续行。小图 A4 OCR 失败后，经本人点击复用副本生成普通 PDF，期间无新的 PUT。 |
| CV08 性能与发布 | 4032×3024 合成试卷、20 轮 × 5 页 A4：Chrome P50 2.088 s、P95 2.525 s，改单页 12 MP JPEG P95 545 ms（8 次）；原生 P50 1.492 s、P95 1.723 s，容器峰值 141 MiB（含容器启动）。本轮增加像素处理，五页 P95 高于上表旧配方基线。隔离超限和中止回收通过；目标设备、真实样本和正式灰度仍是发布门槛。 |

### 新配方的 API 兼容与回退

- `inspect`、`convert` 继续使用 `scan-v1`。`render` 可显式传 `pipeline: "scan-cv-v1"`；可选 `pages[].enhancement` 包含 `sharpen` `[0,1]`、`brightness` 和 `contrast` `[-1,1]`，`profile` 省略时为 `"standard"`。`"professional"` 仅允许纸张滤镜。`original` 不能带非零增强，`bw` 不额外锐化，`photo` 去阴影强度须为 0。
- 新配方增加 `A5`、`B5`、`JIS B5` 和 `custom`；`custom` 时必填 `paperMm: [宽, 高]`，两边均为 `25–650` mm。固定纸型根据矫正后内容决定横纵。云端 PDF 保持原有 150/200/300 PPI；本机 PDF 另可指定 600 PPI，实际像素仍受源图及预算限制。
- 旧 `scan-web-v2` 草稿按旧滤镜编辑；“升级本页滤镜”写入新修订，可撤销。`scan-web-v1` 仍先由本人确认另存旧兼容版，历史和原件保留。需要回退静态页面时先用兼容构建导出已采用新配方的草稿，旧客户端会拒绝打开未知配方。
- Web `VITE_SCAN_CLOUD_CV` 和 API `MLC_SCAN_CV` 缺省关闭。先更新可信调度器再打开新版入队：旧调度器二进制不认识新配方；更新后的调度器可与旧镜像共存，仅领取其已经自检的配方。回退先关新版接收，保留已有作业的查询、撤销与同键回执；再排空或撤销新版队列，方可回到旧调度器。隔离验收镜像沿用已知待审查的 Debian 解码运行层，不能作为云端/OCR 发布批准。
- 本轮可直接复验：Web 在 `MLC_React` 运行 `node --test src/modules/pages/personal_center/hg_scan/hg_scan_{core,cv}.test.js src/api/hg_api_url.test.js`（14 项）、扫描目录 ESLint、`npm run build:release` 或 `npm run build:pre`。配置扩展包的隔离 `pre` 构建中断网复验 HEIC、AVIF 和十页 TIFF 仅转所选两页。Go 在 `MLC_GO` 运行 `go test -race ./internal/modules/document_scan/...`。原生测试在 `scan_opencv` 标签下构建测试二进制，用含匹配 OpenCV 动态库的隔离运行层运行 `TestHGScanCVNativeExamPreservesInk`。不要用主机上未匹配的 OpenCV 替代容器验证。

## 启用、私有存储与回退

| 开关 / 参数 | 行为 |
| --- | --- |
| `VITE_SCAN_LOCAL`、`VITE_SCAN_AUTO_CAPTURE` | `VITE_SCAN_LOCAL=false` 隐藏新入口并停止生成新扫描 SW；已有离线版仍可导出。自动拍摄默认关闭。 |
| `VITE_SCAN_CLOUD`、`VITE_SCAN_OCR`、`VITE_SCAN_CODEC_HEIF`、`VITE_SCAN_CODEC_TIFF` | 缺省关闭。分别控制 Web 云端面板、OCR 选项和两个扩展包发布；扩展单独下载，文档留在本机。 |
| `VITE_SCAN_CLOUD_CV`、`MLC_SCAN_CV` | 缺省关闭。独立控制 Web 使用 `scan-cv-v1` 和 API 接收该配方；只在通过新版原生能力探测时开放排队。 |
| `MLC_SCAN_ENABLED`、`MLC_SCAN_ACCEPTING` | 均默认关闭。前者挂载鉴权路由，要求 Gateway、MySQL 迁移、IAM 目录和私有对象配置；后者允许新输入和任务，并依赖隔离 Worker 的有效自检心跳。关闭接收后保留查询、下载、删除和既有幂等回执。 |
| `MLC_SCAN_OCR`、`MLC_SCAN_HEIF`、`MLC_SCAN_AVIF`、`MLC_SCAN_TIFF` | 分别开放特定云端能力，须同时满足已验证引擎能力；默认关闭。 |
| `MLC_SCAN_S3_ENDPOINT`、`MLC_SCAN_S3_REGION`、`MLC_SCAN_S3_BUCKET`、`MLC_SCAN_S3_CA_FILE` | 服务端配置独立 HTTPS 桶；私有 CA 可选。为 `WRITE`、`READ`、`DELETE` 注入各自的 `MLC_SCAN_S3_<动作>_KEY`、`MLC_SCAN_S3_<动作>_SECRET`。检查写入身份不能删除或读取、清理身份不能写入或读取、读取身份不能列表，外部不得绕过 S3 访问 filer/volume。SeaweedFS 简单 `Write` 同时允许 PUT 和 DELETE，必须用实际 IAM/桶策略限制动作并复验。 |
| `MLC_SCAN_DB_DSN`、`MLC_SCAN_DOCKER_SOCKET`、`MLC_SCAN_ENGINE_IMAGE`、`MLC_SCAN_SCRATCH_DIR` | 仅供可信 `hg_scan_dispatcher`。使用专用数据库账号、本地 Unix Socket、固定 OCI digest、非 root 服务用户和有配额的专用暂存目录（建议服务生命周期管理的临时文件系统）。MySQL TCP 要求可信 TLS。只读输入挂载、容器内临时输出和有界回传；API 服务不挂 Docker Socket。 |
| `MLC_SCAN_MAINTENANCE_ONLY` | `true` 时可信调度器不启动或发布引擎，只处理租约恢复、到期撤销和清理。 |

- IAM 权限为 `scan:job:process`、`scan:job:read`、`scan:job:delete`；新增目录项不自动授予角色。路径始终是 `/api/v1/scan`；输入使用 `application/octet-stream`、`X-Content-SHA256`，提交使用 `Idempotency-Key`。已签名用户的资源查询再验证本人归属，跨账号与不存在返回同样的 404。
- 云端上限：每输入 40 MiB，每作业 30 页及累计原件 150 MiB；每页 40 MP、累计 300 MP；每账号 UTC 日额度 32 个新作业、300 MiB 新原件。队列软限 128 项，网关限制来源和单实例在途，每进程 2 上传/4 下载、每个调度器串行一个作业。原件从上传起最多 24 小时，结果不晚于原件。环境受限或出现积压时关闭新任务，保留本机功能。
- 启用 v2 信封使用 `Accept: application/vnd.mlc.v2+json`，否则保留旧信封。结果是私有、`no-store` 文件字节；Web 复核长度、类型、摘要后才提供保存或对比。已撤销返回 410、同键异参返回 409、错误摘要返回 422。过期租约不能发布；失败、取消及未知提交状态保留补偿登记。应用访问在撤销事务提交后停止，物理回收和备份按平台独立策略执行。
- 回退顺序：先关 `MLC_SCAN_ACCEPTING`，保留鉴权查询/删除和回收；排空或依法撤销短期资产后，把调度器切成仅回收模式，核对桶及清理表。需要移除数据库结构时先收回新增权限绑定，再按 `119 → 118 → 117` 回退；`117 down` 删除扫描专用表，不能替代物理清理，也不能在仍有有效引用时执行。Web 通过关闭相应开关或回退完整静态构建保留旧版缓存与草稿。
