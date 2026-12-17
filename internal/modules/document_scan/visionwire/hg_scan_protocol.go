// Package visionwire 定义 Scan V1 公共配方与可信调度器/隔离引擎的文件协议。
package visionwire

const (
	HGPipeline       = "scan-v1"      // 前后端约定的云端配方编号。
	HGOpenCVVersion  = "4.12.0"       // Web WASM 和 GoCV 使用相同 OpenCV 主版本和次版本。
	HGMaxInputBytes  = 40 << 20       // 单原件字节。
	HGMaxInputBatch  = 150 << 20      // 单批去重后的原件字节。
	HGMaxResultBytes = 150 << 20      // 单结果最大字节。
	HGMaxDimension   = 16000          // 任一轴的最大源像素尺寸。
	HGMaxPagePixels  = 40_000_000     // 单解码页上限。
	HGMaxJobPixels   = 300_000_000    // 单作业选页的像素预算。
	HGMaxPages       = 30             // 单渲染选页上限。
	HGMaxSourcePages = 1000           // 单文档最多探测的可见页数，不静默截断。
	HGRequestFile    = "request.json" // 可信方写入输入卷的配置文件。
	HGResultFile     = "result"       // 引擎在容器临时盘生成、经有界 stdout 回传的最终文件。
	HGFailureFile    = "failure.json" // 退出码 2 时的短 JSON 回执；调度器保存固定类别，不记录原文件信息。
)

// HGScanPage 是 Render 请求的不可变页配方；宽高在 EXIF/容器旋转之后、校正之前。
type HGScanPage struct {
	InputID        string      `json:"inputId"`        // 当前请求批准的原件 UUID。
	SourcePage     int         `json:"sourcePage"`     // 输入的页次，从 1 起计。
	Revision       int32       `json:"revision"`       // 客户端正整数修订。
	OrientedWidth  int         `json:"orientedWidth"`  // 归一方向后的源像素宽度。
	OrientedHeight int         `json:"orientedHeight"` // 归一方向后的源像素高度。
	Corners        [][]float64 `json:"corners"`        // 左上起顺时针四角，归一像素中心。
	Rotation       *int        `json:"rotation"`       // 透视校正后顺时针 0/90/180/270 度。
	Mode           string      `json:"mode"`           // original/document/exam/photo/gray/bw。
	Strength       *float64    `json:"strength"`       // [0,1]；original 为 0。
	Paper          string      `json:"paper"`          // A3/A4/Letter/source，source 为原比例。
}

// HGScanOutput 是 Render 的不可变产物规格。OCR 只有 PDF 可使用。
type HGScanOutput struct {
	Format string `json:"format"` // jpeg/png/pdf。
	PPI    int    `json:"ppi"`    // 纸面的目标采样密度，150/200/300。
	OCR    *bool  `json:"ocr"`    // 是否增加不可见索引层。
}

// HGScanJobSpec 是 Scan API 入队的已规范化参数快照。
type HGScanJobSpec struct {
	Operation  string        `json:"operation"`            // inspect/convert/render。
	Pipeline   string        `json:"pipeline"`             // scan-v1。
	InputID    string        `json:"inputId,omitempty"`    // inspect/convert 的原件 UUID。
	SourcePage int           `json:"sourcePage,omitempty"` // convert 页次，从 1 起计。
	Pages      []HGScanPage  `json:"pages,omitempty"`      // render 输出的不可变顺序。
	Output     *HGScanOutput `json:"output,omitempty"`     // 仅 render 有值。
}

// HGRequest 由可信调度器在独立只读卷中写入。卷中原件的文件名就是服务生成的 UUID。
type HGRequest struct {
	Spec    HGScanJobSpec `json:"spec"`    // 经业务 API 验证并持久化的快照。
	Sources []HGSource    `json:"sources"` // 只列本次任务已验证、实际复制的原件。
}

// HGSource 表示已经检查归属的输入文件；没有文件名、对象 key、用户 ID、URL 或凭据。
type HGSource struct {
	ID    string `json:"id"`    // 在只读卷内的固定 UUID 文件名。
	MIME  string `json:"mime"`  // 仅解码器选择提示，引擎仍按真实字节/容器验证。
	Bytes int64  `json:"bytes"` // 本次下载并核对摘要的字节数。
}

// HGCapabilities 是隔离引擎启动自检回执，仅发布版本和允许排队的类型。
type HGCapabilities struct {
	Pipeline string   `json:"pipeline"` // 可执行的同版本命令。
	OpenCV   string   `json:"opencv"`   // 来自链接的运行时库。
	MIMEs    []string `json:"mimes"`    // 已加载的图像与格式转换组件。
	OCR      bool     `json:"ocr"`      // 同时具备英文、简中与 PDF 合并命令时为 true。
}

// HGInspection 与 Scan inspect 的输出契约对应；原件 EXIF 和容器元数据绝不返回。
type HGInspection struct {
	Pages []HGInspectionPage `json:"pages"` // 完整页次列表；无法可靠枚举时整个 inspect 失败。
}

// HGInspectionPage 表示一个独立源页及方向归一后的可见尺寸。
type HGInspectionPage struct {
	SourcePage     int  `json:"sourcePage"`               // 源页次，从 1 起计。
	OrientedWidth  int  `json:"orientedWidth,omitempty"`  // 可见像素宽度，未知时为 0。
	OrientedHeight int  `json:"orientedHeight,omitempty"` // 可见像素高度，未知时为 0。
	Decodable      bool `json:"decodable"`                // 通过本轮尺寸与格式预检。
}

// HGFailure 是 sandbox 的有界公开失败类别；不存在底层消息与用户数据。
type HGFailure struct {
	Key  string `json:"key"`  // decode_failed/geometry_mismatch/page_invalid/resource_exhausted/ocr_unavailable/unsupported_format。
	Page uint8  `json:"page"` // 选中页序号，从 1 起计；0 表示整项失败。
}
