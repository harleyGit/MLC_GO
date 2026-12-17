package documentscan

import (
	"MLC_GO/internal/response/hgerrors"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
)

const (
	hgScanPipeline      = "scan-v1"        // 云端引擎配方；不能与浏览器本机版本互换。
	hgMaxScanInput      = 40 << 20         // 单输入最大原始字节。
	hgMaxScanTotalInput = 150 << 20        // 按不同原件去重后的单作业总字节。
	hgMaxScanJobBody    = 64 << 10         // 任务 JSON 最大字节，低于公共 Guard 的 1 MiB。
	hgMaxScanDimension  = 16000            // 单图方向归一后任意边的最大像素数。
	hgMaxScanPagePixels = 40_000_000       // 单页声明的最大像素数；Worker 仍须实际探测。
	hgMaxScanJobPixels  = 300_000_000      // 按页次累加的像素预算。
	hgMaxScanPages      = 30               // 单次任务最大页数。
	hgScanTTL           = 24 * time.Hour   // 原件与幂等记录保留窗口。
	hgScanLeaseTTL      = time.Minute      // Worker 领取后单次租约上限。
	hgScanStageTTL      = 15 * time.Minute // 失败上传、失效结果的预登记清理时间。
)

// HGScanPage 为 Scan API render 单页的不可变配方。宽高基于方向归一后的原图；PDF 由 Worker 验证渲染基准。
type HGScanPage struct {
	InputID        string      `json:"inputId"`        // 本人上传 ID，规范格式 UUID。
	SourcePage     int         `json:"sourcePage"`     // 原件页次，从 1 开始。
	Revision       int32       `json:"revision"`       // 客户端正整数修订号。
	OrientedWidth  int         `json:"orientedWidth"`  // 应用方向后的像素宽度。
	OrientedHeight int         `json:"orientedHeight"` // 应用方向后的像素高度。
	Corners        [][]float64 `json:"corners"`        // 左上开始顺时针的归一坐标；缺省写成全幅。
	Rotation       *int        `json:"rotation"`       // 矫正后顺时针度数；必须显式提供 0/90/180/270。
	Mode           string      `json:"mode"`           // original/document/exam/photo/gray/bw。
	Strength       *float64    `json:"strength"`       // [0,1]；original 必须显式为 0。
	Paper          string      `json:"paper"`          // A4/A3/Letter/source，后者保留原比例。
}

// HGScanOutput 为 Scan API render 的输出快照；OCR 只有 PDF 可使用。
type HGScanOutput struct {
	Format string `json:"format"` // jpeg/png/pdf，多个页面只输出 PDF。
	PPI    int    `json:"ppi"`    // 目标采样密度 150/200/300，不将低分辨率放大凑数。
	OCR    *bool  `json:"ocr"`    // 必须显式选择；是否具备能力由引擎检查。
}

// HGScanJobSpec 是已规范化的 Scan API 任务快照；按操作分别验证字段组合。
type HGScanJobSpec struct {
	Operation  string        `json:"operation"`            // inspect/convert/render。
	Pipeline   string        `json:"pipeline"`             // 首期固定 scan-v1。
	InputID    string        `json:"inputId,omitempty"`    // inspect/convert 的本人输入 UUID。
	SourcePage int           `json:"sourcePage,omitempty"` // convert 选中源页，1 起计。
	Pages      []HGScanPage  `json:"pages,omitempty"`      // render 不可变页序。
	Output     *HGScanOutput `json:"output,omitempty"`     // render 产物规格；其他操作为 nil。
}

// HGScanInput 表示 Scan API 可返回的本人原件回执，不包含存储地址或 EXIF。
type HGScanInput struct {
	InputID   string    `json:"inputId"`   // 本人输入 UUID。
	SHA256    string    `json:"sha256"`    // 内容 SHA-256 十六进制小写。
	Bytes     int64     `json:"bytes"`     // 已验证的实际字节数。
	MIME      string    `json:"mime"`      // 根据实际字节确定的类型。
	ExpiresAt time.Time `json:"expiresAt"` // UTC 到期时间。
}

// HGScanJob 表示 Scan API 状态回执；结果三要素只在 succeeded 状态返回。
type HGScanJob struct {
	JobID        string    `json:"jobId"`                  // 服务端生成的任务 UUID。
	Operation    string    `json:"operation"`              // inspect/convert/render。
	State        string    `json:"state"`                  // queued/running/succeeded/failed/cancelled/deleting/deleted/expired。
	Progress     uint8     `json:"progress"`               // 0–100 的整数百分比。
	ExpiresAt    time.Time `json:"expiresAt"`              // 不晚于最早原件的 UTC 到期时间。
	ResultMIME   string    `json:"resultMime,omitempty"`   // 成功时返回实际 MIME。
	ResultBytes  int64     `json:"resultBytes,omitempty"`  // 成功时返回结果实体字节数。
	ResultSHA256 string    `json:"resultSha256,omitempty"` // 成功时返回结果摘要，小写十六进制。
	ErrorKey     string    `json:"errorKey,omitempty"`     // 失败时仅返回已登记的稳定类别。
	FailedPage   uint8     `json:"failedPage,omitempty"`   // 失败的选中页序号，从 1 起计；0 表示无页特异错误。
}

// HGScanDeleteReceipt 为撤销 API 的回执；删除中代表访问权已撤销、等待清理。
type HGScanDeleteReceipt struct {
	State string `json:"state"` // deleting/deleted/cancelled。
}

func hgScanUUID(text string) (string, bool) {
	id, err := uuid.Parse(text)
	return id.String(), err == nil && id != uuid.Nil && len(text) == 36
}

// hgDecodeScanJob 拒绝未知字段、错误的操作组合和尾随 JSON，返回可持久化的规范对象。
func hgDecodeScanJob(body []byte) (HGScanJobSpec, error) {
	var spec HGScanJobSpec
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return spec, hgerrors.Wrap(hgerrors.HGCommonInvalidParam, err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF || spec.Pipeline != hgScanPipeline {
		return spec, hgerrors.HGCommonInvalidParam
	}
	var fields map[string]json.RawMessage
	// 仅检查互斥字段是否出现：显式 null 或 0 也不能用于绕过操作分支。
	if err := json.Unmarshal(body, &fields); err != nil {
		return spec, hgerrors.HGCommonInvalidParam
	}
	switch spec.Operation {
	case "inspect", "convert":
		id, ok := hgScanUUID(spec.InputID)
		if !ok || fields["operation"] == nil || fields["pipeline"] == nil || fields["inputId"] == nil {
			return spec, hgerrors.HGCommonInvalidParam
		}
		spec.InputID = id
		if spec.Operation == "inspect" && len(fields) != 3 ||
			spec.Operation == "convert" && (len(fields) != 4 || fields["sourcePage"] == nil || spec.SourcePage < 1 || spec.SourcePage > 10000) {
			return spec, hgerrors.HGCommonInvalidParam
		}
	case "render":
		if len(fields) != 4 || fields["operation"] == nil || fields["pipeline"] == nil || fields["pages"] == nil || fields["output"] == nil ||
			spec.Output == nil || len(spec.Pages) == 0 || len(spec.Pages) > hgMaxScanPages {
			return spec, hgerrors.HGCommonInvalidParam
		}
		output := spec.Output
		switch output.Format {
		case "jpeg", "png", "pdf":
		default:
			return spec, hgerrors.HGCommonInvalidParam
		}
		if output.OCR == nil || (output.PPI != 150 && output.PPI != 200 && output.PPI != 300) ||
			(output.Format != "pdf" && (len(spec.Pages) != 1 || *output.OCR)) {
			return spec, hgerrors.HGCommonInvalidParam
		}
		var pageFields []map[string]json.RawMessage
		if err := json.Unmarshal(fields["pages"], &pageFields); err != nil {
			return spec, hgerrors.HGCommonInvalidParam
		}
		var pixels int64
		for idx := range spec.Pages {
			page := &spec.Pages[idx]
			if raw := pageFields[idx]["corners"]; raw != nil && !hgCheckScanCornerEncoding(raw) {
				return spec, hgerrors.HGCommonUnprocessable
			}
			if err := hgNormalizeScanPage(page); err != nil {
				return spec, err
			}
			pixels += int64(page.OrientedWidth) * int64(page.OrientedHeight)
			if pixels > hgMaxScanJobPixels {
				return spec, hgerrors.HGCommonBodyTooLarge
			}
		}
	default:
		return spec, hgerrors.HGCommonInvalidParam
	}
	return spec, nil
}

// hgCheckScanCornerEncoding 区分显式 null 与缺省全幅，拒绝 Go 解码零值可能掩盖的空坐标。
func hgCheckScanCornerEncoding(raw json.RawMessage) bool {
	var points [][]*float64
	if err := json.Unmarshal(raw, &points); err != nil || len(points) != 4 {
		return false
	}
	for _, point := range points {
		if len(point) != 2 || point[0] == nil || point[1] == nil {
			return false
		}
	}
	return true
}

func hgNormalizeScanPage(page *HGScanPage) error {
	id, ok := hgScanUUID(page.InputID)
	if !ok || page.SourcePage < 1 || page.SourcePage > 10000 || page.Revision < 1 ||
		page.OrientedWidth < 2 || page.OrientedHeight < 2 || page.OrientedWidth > hgMaxScanDimension || page.OrientedHeight > hgMaxScanDimension ||
		page.Strength == nil || *page.Strength < 0 || *page.Strength > 1 || page.Rotation == nil {
		return hgerrors.HGCommonInvalidParam
	}
	if int64(page.OrientedWidth)*int64(page.OrientedHeight) > hgMaxScanPagePixels {
		return hgerrors.HGCommonBodyTooLarge
	}
	switch *page.Rotation {
	case 0, 90, 180, 270:
	default:
		return hgerrors.HGCommonInvalidParam
	}
	switch page.Mode {
	case "original":
		if *page.Strength != 0 {
			return hgerrors.HGCommonInvalidParam
		}
	case "document", "exam", "photo", "gray", "bw":
	default:
		return hgerrors.HGCommonInvalidParam
	}
	switch page.Paper {
	case "source", "A4", "A3", "Letter":
	default:
		return hgerrors.HGCommonInvalidParam
	}
	if page.Corners == nil {
		page.Corners = [][]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	}
	if !hgValidScanCorners(page.Corners) {
		return hgerrors.HGCommonUnprocessable
	}
	page.InputID = id
	// 语义相同的 -0 和 0 应有同一幂等快照。
	*page.Strength += 0
	for _, point := range page.Corners {
		point[0] += 0
		point[1] += 0
	}
	return nil
}

// hgValidScanCorners 验证画面坐标的范围、凸性、最短边、有向面积和交叉。
func hgValidScanCorners(points [][]float64) bool {
	if len(points) != 4 {
		return false
	}
	for _, point := range points {
		if len(point) != 2 || !hgScanUnit(point[0]) || !hgScanUnit(point[1]) {
			return false
		}
	}
	var area float64
	for i, a := range points {
		b, c := points[(i+1)%4], points[(i+2)%4]
		dx, dy := b[0]-a[0], b[1]-a[1]
		if math.Hypot(dx, dy) < 0.01 || dx*(c[1]-b[1])-dy*(c[0]-b[0]) <= 1e-8 {
			return false
		}
		area += a[0]*b[1] - a[1]*b[0]
	}
	return area >= 0.01
}

func hgScanUnit(value float64) bool { return value >= 0 && value <= 1 }

// hgScanSnapshot 固定字段顺序、保留选页顺序，并单独计算锁序使用的输入去重列表。
func hgScanSnapshot(spec HGScanJobSpec) ([]byte, [32]byte, []string, error) {
	inputs := []string{spec.InputID}
	if spec.Operation == "render" {
		inputs = make([]string, 0, len(spec.Pages))
		for _, page := range spec.Pages {
			inputs = append(inputs, page.InputID)
		}
		slices.Sort(inputs)
		inputs = slices.Compact(inputs)
	}
	snapshot, err := json.Marshal(spec)
	return snapshot, sha256.Sum256(snapshot), inputs, err
}
