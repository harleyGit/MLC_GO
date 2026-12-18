//go:build scan_opencv

// 隔离引擎只读输入卷，不接受外部 URL，也没有数据库或对象存储凭据。
package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gocv.io/x/gocv"
)

const (
	hgInputDir  = "/scan-in"  // 可信调度器挂载的只读原件和参数快照。
	hgOutputDir = "/scan-out" // 只允许发布本次结果，禁止写入用户或配置目录。
)

var hgInputName = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func main() {
	gocv.SetNumThreads(1)
	if len(os.Args) != 2 || gocv.OpenCVVersion() != wire.HGOpenCVVersion || gocv.Version() != wire.HGGoCVVersion {
		os.Exit(1)
	}
	capabilities := hgEngineCapabilities()
	if os.Args[1] == "probe" {
		if !hgOpenCVSelfCheck() || json.NewEncoder(os.Stdout).Encode(capabilities) != nil {
			os.Exit(1)
		}
		return
	}
	if os.Args[1] != "process" {
		os.Exit(1)
	}
	request, sources, ok := hgReadVisionRequest(capabilities)
	if !ok {
		hgReportVisionFailure("unsupported_format", 0)
		return
	}
	key, failedPage := hgExecuteVision(request.Spec, sources, capabilities)
	if key != "" {
		hgReportVisionFailure(key, failedPage)
	}
	file, err := os.Open(filepath.Join(hgOutputDir, wire.HGResultFile))
	if err != nil {
		os.Exit(1)
	}
	written, streamErr := io.Copy(os.Stdout, io.LimitReader(file, wire.HGMaxResultBytes+1))
	file.Close()
	if streamErr != nil || written < 1 || written > wire.HGMaxResultBytes {
		os.Exit(1)
	}
}

func hgReportVisionFailure(key string, page uint8) {
	_ = json.NewEncoder(os.Stdout).Encode(wire.HGFailure{Key: key, Page: page})
	os.Exit(2)
}

// hgEngineCapabilities 只发布运行时实际具备的编解码与中英文 OCR。
func hgEngineCapabilities() wire.HGCapabilities {
	mimes := []string{"image/jpeg", "image/png", "image/webp", "image/tiff"}
	if hgTools("pdfinfo", "pdftoppm") {
		mimes = append(mimes, "application/pdf")
	}
	if hgTools("heif-info") && hgHEIFDecoder() != "" {
		mimes = append(mimes, "image/heic", "image/avif")
	}
	var ocr bool
	if hgTools("tesseract", "pdfunite") {
		if langs, err := hgCommandOutput("tesseract", "--list-langs"); err == nil {
			items := strings.Fields(langs)
			ocr = slices.Contains(items, "chi_sim") && slices.Contains(items, "eng")
		}
	}
	return wire.HGCapabilities{Pipeline: wire.HGPipeline, RenderPipeline: wire.HGCVPipeline,
		OpenCV: gocv.OpenCVVersion(), GoCV: gocv.Version(), MIMEs: mimes, OCR: ocr}
}

// 新版 libheif 将 heif-convert 改名为 heif-dec，两者本地文件参数一致。
func hgHEIFDecoder() string {
	for _, name := range []string{"heif-dec", "heif-convert"} {
		if hgTools(name) {
			return name
		}
	}
	return ""
}

func hgTools(names ...string) bool {
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			return false
		}
	}
	return true
}

// hgReadVisionRequest 只消费有界快照、已声明的原件和只读卷中的常规文件。
func hgReadVisionRequest(capabilities wire.HGCapabilities) (wire.HGRequest, map[string]wire.HGSource, bool) {
	var request wire.HGRequest
	config, err := os.Open(filepath.Join(hgInputDir, wire.HGRequestFile))
	if err != nil {
		return request, nil, false
	}
	defer config.Close()
	in := json.NewDecoder(io.LimitReader(config, 128<<10))
	in.DisallowUnknownFields()
	if in.Decode(&request) != nil || in.Decode(new(json.RawMessage)) != io.EOF ||
		len(request.Sources) == 0 || len(request.Sources) > wire.HGMaxPages {
		return request, nil, false
	}
	if request.Spec.Pipeline != capabilities.Pipeline &&
		!(request.Spec.Operation == "render" && request.Spec.Pipeline == capabilities.RenderPipeline) {
		return request, nil, false
	}
	sources := make(map[string]wire.HGSource, len(request.Sources))
	var total int64
	for _, source := range request.Sources {
		if !hgInputName.MatchString(source.ID) || source.Bytes < 1 || source.Bytes > wire.HGMaxInputBytes ||
			!slices.Contains(capabilities.MIMEs, source.MIME) || sources[source.ID].ID != "" {
			return request, nil, false
		}
		info, err := os.Lstat(filepath.Join(hgInputDir, source.ID))
		if err != nil || !info.Mode().IsRegular() || info.Size() != source.Bytes {
			return request, nil, false
		}
		total += source.Bytes
		if total > wire.HGMaxInputBatch {
			return request, nil, false
		}
		sources[source.ID] = source
	}
	return request, sources, true
}

func hgExecuteVision(spec wire.HGScanJobSpec, sources map[string]wire.HGSource, caps wire.HGCapabilities) (string, uint8) {
	result := filepath.Join(hgOutputDir, wire.HGResultFile)
	switch spec.Operation {
	case "inspect":
		pages, err := hgProbeSource(sources[spec.InputID])
		if err != nil {
			return hgDecodeKey(err), 0
		}
		data, err := json.Marshal(wire.HGInspection{Pages: pages})
		if err != nil || os.WriteFile(result, data, 0600) != nil {
			return "resource_exhausted", 0
		}
		return "", 0
	case "convert":
		img, err := hgLoadSource(sources[spec.InputID], spec.SourcePage)
		if err != nil {
			return hgDecodeKey(err), 1
		}
		defer img.Close()
		if err := hgWriteImage(result, gocv.PNGFileExt, img); err != nil {
			return "resource_exhausted", 1
		}
		return "", 0
	case "render":
		return hgRenderVision(spec, sources, caps, result)
	default:
		return "unsupported_format", 0
	}
}
