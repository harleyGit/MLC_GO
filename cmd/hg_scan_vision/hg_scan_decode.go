//go:build scan_opencv

package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"gocv.io/x/gocv"
	_ "golang.org/x/image/webp"
)

var (
	hgErrPage     = errors.New("源页不存在")
	hgErrPixels   = errors.New("源页超过像素预算")
	hgErrFormat   = errors.New("容器或序列格式不受支持")
	hgErrDecode   = errors.New("源页无法解码")
	hgPDFPages    = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)
	hgPDFBox      = regexp.MustCompile(`(?m)^Page\s+(\d+)\s+CropBox:\s+(-?[0-9.]+)\s+(-?[0-9.]+)\s+(-?[0-9.]+)\s+(-?[0-9.]+)`)
	hgPDFRotation = regexp.MustCompile(`(?m)^Page\s+(\d+)\s+rot:\s+(-?\d+)`)
	hgHEIFSize    = regexp.MustCompile(`(?m)^image:\s*(\d+)\s*x\s*(\d+)\s+\(id=`)
)

type hgCappedBuffer struct {
	bytes.Buffer     // CLI 元数据、语言表或自检输出；绝不写入服务日志。
	limit        int // 单次 stdin/stdout 控制面字节预算。
}

func (b *hgCappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, hgErrPixels
	}
	return b.Buffer.Write(p)
}

// hgCommandOutput 只接收固定二进制、固定参数与只读卷文件，禁止 shell、用户字符串或外网来源。
func hgCommandOutput(name string, args ...string) (string, error) {
	var stdout hgCappedBuffer
	stdout.limit = 512 << 10
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, io.Discard
	// 子进程在同一只读、无网络 OCI 沙箱中，整个作业超时时由可信调度器终止容器。
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LC_ALL=C", "HOME=/tmp", "TMPDIR=/tmp", "OMP_THREAD_LIMIT=1"}
	if err := cmd.Run(); err != nil {
		return "", hgErrDecode
	}
	return stdout.String(), nil
}

func hgDecodeKey(err error) string {
	switch {
	case errors.Is(err, hgErrPage):
		return "page_invalid"
	case errors.Is(err, hgErrPixels):
		return "resource_exhausted"
	case errors.Is(err, hgErrFormat):
		return "unsupported_format"
	default:
		return "decode_failed"
	}
}

func hgCheckVisionSize(width, height int) bool {
	return width >= 2 && height >= 2 && width <= wire.HGMaxDimension && height <= wire.HGMaxDimension &&
		int64(width)*int64(height) <= wire.HGMaxPagePixels
}

func hgProbeSource(source wire.HGSource) ([]wire.HGInspectionPage, error) {
	if source.ID == "" {
		return nil, hgErrPage
	}
	path := filepath.Join(hgInputDir, source.ID)
	switch source.MIME {
	case "application/pdf":
		return hgProbePDF(path)
	case "image/heic", "image/avif":
		return hgProbeHEIF(path)
	case "image/tiff":
		return hgProbeTIFF(path)
	case "image/png", "image/jpeg", "image/webp":
		if err := hgProbeStaticImage(path, source); err != nil {
			return nil, err
		}
		mat := gocv.IMRead(path, gocv.IMReadColor)
		defer mat.Close()
		if mat.Empty() {
			return nil, hgErrDecode
		}
		return []wire.HGInspectionPage{hgInspectedPage(1, mat.Cols(), mat.Rows())}, nil
	default:
		return nil, hgErrFormat
	}
}

func hgInspectedPage(number, width, height int) wire.HGInspectionPage {
	return wire.HGInspectionPage{SourcePage: number, OrientedWidth: width, OrientedHeight: height, Decodable: hgCheckVisionSize(width, height)}
}

// hgProbeStaticImage 在调用本机解码器前读尺寸、类型和动画标识，不依赖后缀。
func hgProbeStaticImage(path string, source wire.HGSource) error {
	file, err := os.Open(path)
	if err != nil {
		return hgErrDecode
	}
	defer file.Close()
	info, format, err := image.DecodeConfig(file)
	if err != nil || "image/"+format != source.MIME {
		return hgErrDecode
	}
	if !hgCheckVisionSize(info.Width, info.Height) {
		return hgErrPixels
	}
	switch format {
	case "png":
		var header [8]byte
		for offset, count := int64(8), 0; count < 2048 && offset+12 <= source.Bytes; count++ {
			if _, err := file.ReadAt(header[:], offset); err != nil {
				return hgErrDecode
			}
			offset += int64(binary.BigEndian.Uint32(header[:4])) + 12
			if offset > source.Bytes {
				return hgErrDecode
			}
			switch string(header[4:]) {
			case "acTL", "fdAT", "fcTL":
				return hgErrFormat
			case "IEND":
				if offset != source.Bytes {
					return hgErrDecode
				}
				return nil
			}
		}
		return hgErrDecode
	case "webp":
		var header [9]byte
		for offset, count := int64(12), 0; count < 2048 && offset+9 <= source.Bytes; count++ {
			if _, err := file.ReadAt(header[:], offset); err != nil {
				return hgErrDecode
			}
			size := int64(binary.LittleEndian.Uint32(header[4:8]))
			offset += 8 + size + size%2
			if offset > source.Bytes {
				return hgErrDecode
			}
			switch string(header[:4]) {
			case "ANIM", "ANMF":
				return hgErrFormat
			case "VP8X":
				if header[8]&2 != 0 {
					return hgErrFormat
				}
			}
			if offset == source.Bytes {
				return nil
			}
		}
		return hgErrDecode
	}
	return nil
}

// hgProbeTIFF 枚举 classic TIFF 第一级 IFD，只读尺寸/旋转等固定整数，避免在探测阶段解压像素。
func hgProbeTIFF(path string) ([]wire.HGInspectionPage, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, hgErrDecode
	}
	defer file.Close()
	var head [8]byte
	if _, err := io.ReadFull(file, head[:]); err != nil {
		return nil, hgErrDecode
	}
	var order binary.ByteOrder
	switch string(head[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return nil, hgErrFormat
	}
	if order.Uint16(head[2:4]) != 42 {
		return nil, hgErrFormat // BigTIFF 是独立兼容格式。
	}
	pages := make([]wire.HGInspectionPage, 0, 4)
	seen := make(map[uint32]bool)
	for offset := order.Uint32(head[4:]); offset != 0; {
		if len(pages) >= wire.HGMaxSourcePages || seen[offset] || offset < 8 {
			return nil, hgErrFormat
		}
		seen[offset] = true
		var entryCount [2]byte
		if _, err := file.ReadAt(entryCount[:], int64(offset)); err != nil {
			return nil, hgErrDecode
		}
		count := int(order.Uint16(entryCount[:]))
		if count == 0 || count > 1024 {
			return nil, hgErrFormat
		}
		fields := make([]byte, count*12+4)
		if _, err := file.ReadAt(fields, int64(offset)+2); err != nil {
			return nil, hgErrDecode
		}
		var width, height, orientation int
		for i := 0; i < count; i++ {
			field := fields[i*12 : (i+1)*12]
			if order.Uint32(field[4:8]) != 1 {
				continue
			}
			var value int
			switch order.Uint16(field[2:4]) {
			case 3:
				value = int(order.Uint16(field[8:10]))
			case 4:
				value = int(order.Uint32(field[8:12]))
			default:
				continue
			}
			switch order.Uint16(field[:2]) {
			case 256:
				width = value
			case 257:
				height = value
			case 274:
				orientation = value
			}
		}
		if orientation >= 5 && orientation <= 8 {
			width, height = height, width
		}
		pages = append(pages, hgInspectedPage(len(pages)+1, width, height))
		offset = order.Uint32(fields[count*12:])
	}
	if len(pages) == 0 {
		return nil, hgErrDecode
	}
	return pages, nil
}

// hgProbeHEIF 首期限定单主图。容器序列与多主图不在选页结果里静默折叠。
func hgProbeHEIF(path string) ([]wire.HGInspectionPage, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, hgErrDecode
	}
	defer file.Close()
	var head [256]byte
	n, _ := file.Read(head[:])
	size := int(binary.BigEndian.Uint32(head[:4]))
	if n < 16 || size < 16 || size > n || size%4 != 0 || string(head[4:8]) != "ftyp" {
		return nil, hgErrFormat
	}
	for i := 8; i < size; i += 4 {
		switch string(head[i : i+4]) {
		case "avis", "msf1", "hevc", "hevx":
			return nil, hgErrFormat
		}
	}
	info, err := hgCommandOutput("heif-info", path)
	if err != nil {
		return nil, err
	}
	list := hgHEIFSize.FindAllStringSubmatch(info, 2)
	if len(list) != 1 {
		return nil, hgErrFormat
	}
	w, _ := strconv.Atoi(list[0][1])
	h, _ := strconv.Atoi(list[0][2])
	return []wire.HGInspectionPage{hgInspectedPage(1, w, h)}, nil
}

// hgProbePDF 用旋转后的可见 CropBox 按 200 ppi 取整，密码由客户端在本机处理，不进入云端。
func hgProbePDF(path string) ([]wire.HGInspectionPage, error) {
	output, err := hgCommandOutput("pdfinfo", path)
	if err != nil {
		return nil, err
	}
	summary := hgPDFPages.FindStringSubmatch(output)
	if len(summary) != 2 {
		return nil, hgErrDecode
	}
	count, _ := strconv.Atoi(summary[1])
	if count < 1 || count > wire.HGMaxSourcePages {
		return nil, hgErrPixels
	}
	output, err = hgCommandOutput("pdfinfo", "-f", "1", "-l", strconv.Itoa(count), "-box", path)
	if err != nil {
		return nil, err
	}
	rotations := make(map[int]int, count)
	for _, found := range hgPDFRotation.FindAllStringSubmatch(output, count) {
		page, _ := strconv.Atoi(found[1])
		rotations[page], _ = strconv.Atoi(found[2])
	}
	pages := make([]wire.HGInspectionPage, count)
	for _, found := range hgPDFBox.FindAllStringSubmatch(output, count) {
		index, _ := strconv.Atoi(found[1])
		if index < 1 || index > count {
			return nil, hgErrDecode
		}
		x0, _ := strconv.ParseFloat(found[2], 64)
		y0, _ := strconv.ParseFloat(found[3], 64)
		x1, _ := strconv.ParseFloat(found[4], 64)
		y1, _ := strconv.ParseFloat(found[5], 64)
		width := int(math.Round((x1 - x0) * 200 / 72))
		height := int(math.Round((y1 - y0) * 200 / 72))
		if rotations[index]%180 != 0 {
			width, height = height, width
		}
		pages[index-1] = hgInspectedPage(index, width, height)
	}
	for _, page := range pages {
		if page.SourcePage == 0 {
			return nil, hgErrDecode
		}
	}
	return pages, nil
}

// hgLoadSource 预检后只解码实际选中的一页。返回的 Mat 归调用者负责关闭。
func hgLoadSource(source wire.HGSource, number int) (gocv.Mat, error) {
	if source.ID == "" || number < 1 {
		return gocv.Mat{}, hgErrPage
	}
	path := filepath.Join(hgInputDir, source.ID)
	switch source.MIME {
	case "image/jpeg", "image/png", "image/webp":
		if number != 1 {
			return gocv.Mat{}, hgErrPage
		}
		if err := hgProbeStaticImage(path, source); err != nil {
			return gocv.Mat{}, err
		}
		flag := gocv.IMReadColor
		if source.MIME == "image/png" {
			flag = gocv.IMReadUnchanged // PNG 的 Alpha 只在 JPEG、纸面或 OCR 排版时转白底。
		}
		return hgValidatedMat(gocv.IMRead(path, flag))
	case "image/tiff":
		pages, err := hgProbeTIFF(path)
		if err := hgCheckSelectedPage(pages, number, err); err != nil {
			return gocv.Mat{}, err
		}
		mat := gocv.IMReadMulti_WithParams(path, number-1, 1, gocv.IMReadColor)
		if len(mat) != 1 {
			for i := range mat {
				mat[i].Close()
			}
			return gocv.Mat{}, hgErrDecode
		}
		return hgValidatedMat(mat[0])
	case "application/pdf", "image/heic", "image/avif":
		return hgLoadConvertedSource(path, source.MIME, number)
	default:
		return gocv.Mat{}, hgErrFormat
	}
}

func hgCheckSelectedPage(pages []wire.HGInspectionPage, ordinal int, err error) error {
	if err != nil {
		return err
	}
	if ordinal < 1 || ordinal > len(pages) {
		return hgErrPage
	}
	if !pages[ordinal-1].Decodable {
		return hgErrPixels
	}
	return nil
}

func hgLoadConvertedSource(path, mime string, number int) (gocv.Mat, error) {
	var pages []wire.HGInspectionPage
	var err error
	if mime == "application/pdf" {
		pages, err = hgProbePDF(path)
	} else {
		pages, err = hgProbeHEIF(path)
	}
	if err := hgCheckSelectedPage(pages, number, err); err != nil {
		return gocv.Mat{}, err
	}
	dir, err := os.MkdirTemp("", "hg-scan-decode-")
	if err != nil {
		return gocv.Mat{}, hgErrPixels
	}
	defer os.RemoveAll(dir)
	stem := filepath.Join(dir, "page")
	if mime == "application/pdf" {
		n := strconv.Itoa(number)
		_, err = hgCommandOutput("pdftoppm", "-cropbox", "-r", "200", "-f", n, "-l", n, "-singlefile", "-png", path, stem)
	} else {
		_, err = hgCommandOutput(hgHEIFDecoder(), path, stem+".png")
	}
	if err != nil {
		return gocv.Mat{}, err
	}
	mat, err := hgValidatedMat(gocv.IMRead(stem+".png", gocv.IMReadColor))
	if err != nil || mime != "application/pdf" {
		return mat, err
	}
	// Poppler 画布可能按上取整，客户端契约按 CropBox 四舍五入。只在误差不超过 1 px 时统一。
	w, h := pages[number-1].OrientedWidth, pages[number-1].OrientedHeight
	if mat.Cols() == w && mat.Rows() == h {
		return mat, nil
	}
	defer mat.Close()
	if math.Abs(float64(mat.Cols()-w)) > 1 || math.Abs(float64(mat.Rows()-h)) > 1 {
		return gocv.Mat{}, hgErrDecode
	}
	resized := gocv.NewMat()
	if err := gocv.Resize(mat, &resized, image.Pt(w, h), 0, 0, gocv.InterpolationArea); err != nil {
		resized.Close()
		return gocv.Mat{}, hgErrDecode
	}
	return resized, nil
}

func hgValidatedMat(mat gocv.Mat) (gocv.Mat, error) {
	if mat.Empty() {
		mat.Close()
		return gocv.Mat{}, hgErrDecode
	}
	if !hgCheckVisionSize(mat.Cols(), mat.Rows()) {
		mat.Close()
		return gocv.Mat{}, hgErrPixels
	}
	return mat, nil
}
