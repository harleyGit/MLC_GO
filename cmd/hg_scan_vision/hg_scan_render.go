//go:build scan_opencv

package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"gocv.io/x/gocv"
)

var hgClockwise = map[int][4]int{0: {0, 1, 2, 3}, 90: {1, 2, 3, 0}, 180: {2, 3, 0, 1}, 270: {3, 0, 1, 2}}

type hgVisionOutputPage struct {
	file string  // 本次作业内的 JPEG 或 OCR 中间 PDF 路径。
	w    int     // 内容图像像素宽。
	h    int     // 内容图像像素高。
	pw   float64 // PDF 页宽，单位 pt。
	ph   float64 // PDF 页高，单位 pt。
}

// hgOpenCVSelfCheck 用四个颜色区验证透视后的方向，再实际执行灰度/二值化和 JPEG 编码。
func hgOpenCVSelfCheck() bool {
	img := gocv.NewMatWithSize(64, 64, gocv.MatTypeCV8UC3)
	defer img.Close()
	input, err := img.DataPtrUint8()
	if err != nil {
		return false
	}
	colors := [4][3]byte{{20, 30, 230}, {50, 210, 25}, {220, 50, 80}, {40, 210, 230}}
	for y := range 64 {
		for x := range 64 {
			quadrant := 0
			if y >= 32 {
				quadrant = 3
			}
			if x >= 32 {
				if y < 32 {
					quadrant++
				} else {
					quadrant--
				}
			}
			copy(input[(y*64+x)*3:], colors[quadrant][:])
		}
	}
	rotation := 90
	strength := 0.0
	page := wire.HGScanPage{Rotation: &rotation, Strength: &strength, Corners: [][]float64{{.12, .1}, {.9, .14}, {.85, .9}, {.08, .88}}}
	transformed, err := hgCorrectVision(img, page, 42, 48)
	if err != nil {
		return false
	}
	defer transformed.Close()
	if transformed.Cols() != 42 || transformed.Rows() != 48 {
		return false
	}
	for i, point := range []image.Point{{0, 0}, {41, 0}, {41, 47}, {0, 47}} {
		pixel := transformed.GetVecbAt(point.Y, point.X)
		if [3]byte{pixel[0], pixel[1], pixel[2]} != colors[(i+3)%4] {
			return false
		}
	}
	page.Mode = "gray"
	if hgApplyCVVisionRecipe(&transformed, page, false) != nil {
		return false
	}
	gray := transformed.GetVecbAt(0, 0)
	if gray[0] != gray[2] || gray[0] == colors[3][0] {
		return false
	}
	page.Mode = "bw"
	if hgApplyCVVisionRecipe(&transformed, page, false) != nil {
		return false
	}
	binary, err := transformed.DataPtrUint8()
	if err != nil {
		return false
	}
	var white, black bool
	for i := 0; i < len(binary); i += 3 {
		if binary[i] != 0 && binary[i] != 255 {
			return false
		}
		black = black || binary[i] == 0
		white = white || binary[i] == 255
	}
	out, err := gocv.IMEncode(gocv.JPEGFileExt, transformed)
	if err != nil {
		return false
	}
	defer out.Close()
	return white && black && out.Len() > 8
}

func hgRenderVision(spec wire.HGScanJobSpec, sources map[string]wire.HGSource, caps wire.HGCapabilities, result string) (string, uint8) {
	if spec.Output == nil || spec.Output.OCR == nil || len(spec.Pages) < 1 || len(spec.Pages) > wire.HGMaxPages ||
		(spec.Output.PPI != 150 && spec.Output.PPI != 200 && spec.Output.PPI != 300) {
		return "unsupported_format", 0
	}
	format := spec.Output.Format
	if (format != "jpeg" && format != "png" && format != "pdf") || (format != "pdf" && len(spec.Pages) != 1) {
		return "unsupported_format", 0
	}
	ocr := *spec.Output.OCR
	if ocr && (format != "pdf" || !caps.OCR) {
		return "ocr_unavailable", 0
	}
	dir, err := os.MkdirTemp("", "hg-render-")
	if err != nil {
		return "resource_exhausted", 0
	}
	defer os.RemoveAll(dir)
	pixels := int64(0)
	pages := make([]hgVisionOutputPage, 0, len(spec.Pages))
	for i, page := range spec.Pages {
		if !hgCheckVisionSize(page.OrientedWidth, page.OrientedHeight) || page.Rotation == nil || page.Strength == nil {
			return "geometry_mismatch", uint8(i + 1)
		}
		pixels += int64(page.OrientedWidth) * int64(page.OrientedHeight)
		if pixels > wire.HGMaxJobPixels {
			return "resource_exhausted", uint8(i + 1)
		}
		destination := result
		if format == "pdf" {
			destination = filepath.Join(dir, fmt.Sprintf("page-%02d", i+1))
		}
		out, key := hgRenderVisionPage(sources[page.InputID], page, *spec.Output, spec.Pipeline, destination)
		if key != "" {
			return key, uint8(i + 1)
		}
		pages = append(pages, out)
	}
	if format != "pdf" {
		return "", 0
	}
	if ocr {
		if len(pages) == 1 {
			if err := hgCopyVisionResult(pages[0].file, result); err != nil {
				return "resource_exhausted", 0
			}
		} else {
			args := make([]string, 0, len(pages)+1)
			for _, page := range pages {
				args = append(args, page.file)
			}
			if _, err := hgCommandOutput("pdfunite", append(args, result)...); err != nil {
				return "ocr_unavailable", 0
			}
		}
		return "", 0
	}
	if err := hgWriteVisionPDF(result, pages); err != nil {
		return "resource_exhausted", 0
	}
	return "", 0
}

// hgRenderVisionPage 在单页函数内释放所有 Mat；几何不匹配时不按旧角点截取。
func hgRenderVisionPage(source wire.HGSource, page wire.HGScanPage, output wire.HGScanOutput, pipeline, path string) (hgVisionOutputPage, string) {
	var out hgVisionOutputPage
	src, err := hgLoadSource(source, page.SourcePage)
	if err != nil {
		return out, hgDecodeKey(err)
	}
	defer src.Close()
	if src.Cols() != page.OrientedWidth || src.Rows() != page.OrientedHeight {
		return out, "geometry_mismatch"
	}
	width, height, valid := hgVisionDimensions(page)
	if !valid {
		return out, "geometry_mismatch"
	}
	out.pw, out.ph = hgVisionPaper(page.Paper, width, height)
	if page.Paper == "custom" && pipeline == wire.HGCVPipeline {
		if len(page.PaperMM) != 2 || !(page.PaperMM[0] >= 25 && page.PaperMM[0] <= 650 && page.PaperMM[1] >= 25 && page.PaperMM[1] <= 650) {
			return out, "geometry_mismatch"
		}
		out.pw, out.ph = page.PaperMM[0]*72/25.4, page.PaperMM[1]*72/25.4
	}
	ratio := 1.0
	if page.Paper != "source" {
		ratio = min(1.0, out.pw*float64(output.PPI)/72/float64(width), out.ph*float64(output.PPI)/72/float64(height))
	}
	ratio = min(ratio, math.Sqrt(float64(wire.HGMaxPagePixels)/float64(int64(width)*int64(height))))
	out.w, out.h = max(2, int(math.Round(float64(width)*ratio))), max(2, int(math.Round(float64(height)*ratio)))
	premultiply := pipeline == wire.HGCVPipeline && src.Channels() == 4 && (ratio < 1 || !hgVisionFullQuad(page.Corners))
	if premultiply {
		if err := hgVisionAlpha(&src, false); err != nil {
			return out, "resource_exhausted"
		}
	}
	mat, err := hgCorrectVision(src, page, out.w, out.h)
	if err != nil {
		return out, "geometry_mismatch"
	}
	defer mat.Close()
	if premultiply {
		if err := hgVisionAlpha(&mat, true); err != nil {
			return out, "resource_exhausted"
		}
	}
	if pipeline == wire.HGCVPipeline {
		err = hgApplyCVVisionRecipe(&mat, page, output.Format != "png")
	} else {
		err = hgApplyVisionRecipe(&mat, page.Mode, *page.Strength, output.Format != "png")
	}
	if err != nil {
		return out, "resource_exhausted"
	}
	if *output.OCR {
		out.file, err = hgOCRVisionPage(mat, out, output.PPI, path)
		if err != nil {
			return out, "ocr_unavailable"
		}
		return out, ""
	}
	extent := gocv.JPEGFileExt
	paper := output.Format == "pdf"
	if output.Format == "png" {
		extent = gocv.PNGFileExt
	}
	if paper {
		path += ".jpg"
	}
	out.file = path
	if err := hgWriteImage(path, extent, mat); err != nil {
		return out, "resource_exhausted"
	}
	return out, ""
}

func hgVisionDimensions(page wire.HGScanPage) (int, int, bool) {
	if len(page.Corners) != 4 {
		return 0, 0, false
	}
	for _, point := range page.Corners {
		if len(point) != 2 || !hgUnitVision(point[0]) || !hgUnitVision(point[1]) {
			return 0, 0, false
		}
	}
	var area float64
	var edges [4]float64
	for index, a := range page.Corners {
		b, c := page.Corners[(index+1)%4], page.Corners[(index+2)%4]
		dx, dy := b[0]-a[0], b[1]-a[1]
		if math.Hypot(dx, dy) < .01 || dx*(c[1]-b[1])-dy*(c[0]-b[0]) <= 1e-8 {
			return 0, 0, false
		}
		area += a[0]*b[1] - a[1]*b[0]
		edges[index] = math.Hypot(dx*float64(page.OrientedWidth-1), dy*float64(page.OrientedHeight-1))
	}
	w := max(2, min(wire.HGMaxDimension, int(math.Round(max(edges[0], edges[2])))+1))
	h := max(2, min(wire.HGMaxDimension, int(math.Round(max(edges[1], edges[3])))+1))
	if *page.Rotation%180 != 0 {
		w, h = h, w
	}
	return w, h, area >= .01
}

func hgUnitVision(v float64) bool { return v >= 0 && v <= 1 }

// hgVisionFullQuad 只在四角已通过尺寸和凸性校验后调用。原像素直采时无需预乘再舍入颜色。
func hgVisionFullQuad(points [][]float64) bool {
	return points[0][0] == 0 && points[0][1] == 0 && points[1][0] == 1 && points[1][1] == 0 &&
		points[2][0] == 1 && points[2][1] == 1 && points[3][0] == 0 && points[3][1] == 1
}

func hgVisionPaper(kind string, width, height int) (float64, float64) {
	var w, h float64
	switch kind {
	case "A4":
		w, h = 210, 297
	case "A3":
		w, h = 297, 420
	case "A5":
		w, h = 148, 210
	case "B5":
		w, h = 176, 250
	case "JIS B5":
		w, h = 182, 257
	case "Letter":
		w, h = 215.9, 279.4
	default:
		return float64(width) * 72 / 200, float64(height) * 72 / 200
	}
	if width > height {
		w, h = h, w
	}
	return w * 72 / 25.4, h * 72 / 25.4
}

// hgCorrectVision 用同一个投影矩阵完成四角、缩放及顺时针旋转。
func hgCorrectVision(src gocv.Mat, page wire.HGScanPage, width, height int) (gocv.Mat, error) {
	order, ok := hgClockwise[*page.Rotation]
	if !ok || !hgCheckVisionSize(width, height) {
		return gocv.Mat{}, hgErrPixels
	}
	destCorners := [4]gocv.Point2f{{X: 0, Y: 0}, {X: float32(width - 1), Y: 0},
		{X: float32(width - 1), Y: float32(height - 1)}, {X: 0, Y: float32(height - 1)}}
	pointsA := make([]gocv.Point2f, 4)
	pointsB := make([]gocv.Point2f, 4)
	for i, point := range page.Corners {
		pointsA[i] = gocv.Point2f{X: float32(point[0] * float64(src.Cols()-1)), Y: float32(point[1] * float64(src.Rows()-1))}
		pointsB[i] = destCorners[order[i]]
	}
	a := gocv.NewPoint2fVectorFromPoints(pointsA)
	defer a.Close()
	b := gocv.NewPoint2fVectorFromPoints(pointsB)
	defer b.Close()
	transform := gocv.GetPerspectiveTransform2f(a, b)
	defer transform.Close()
	dest := gocv.NewMat()
	if err := gocv.WarpPerspectiveWithParams(src, &dest, transform, image.Pt(width, height),
		gocv.InterpolationLinear, gocv.BorderReplicate, color.RGBA{}); err != nil {
		dest.Close()
		return gocv.Mat{}, err
	}
	return dest, nil
}

// hgVisionPixels 统一解码后的 8 位 BGR(A)；data 的生命周期受 Mat 约束。
func hgVisionPixels(mat *gocv.Mat) ([]byte, int, error) {
	if mat.Channels() == 1 {
		if err := gocv.CvtColor(*mat, mat, gocv.ColorGrayToBGR); err != nil {
			return nil, 0, err
		}
	}
	channels := mat.Channels()
	if mat.Type() != gocv.MatTypeCV8UC3 && mat.Type() != gocv.MatTypeCV8UC4 {
		target := gocv.MatTypeCV8UC3
		if channels == 4 {
			target = gocv.MatTypeCV8UC4
		}
		if err := mat.ConvertToWithParams(mat, target, 1.0/257, 0); err != nil {
			return nil, 0, err
		}
	}
	imageBytes, err := mat.DataPtrUint8()
	if err != nil || (channels != 3 && channels != 4) {
		return nil, 0, hgErrDecode
	}
	return imageBytes, channels, nil
}

// hgVisionAlpha 在重采样前预乘 Alpha，之后恢复普通 BGRA，避免透明边缘串色。
func hgVisionAlpha(mat *gocv.Mat, restore bool) error {
	data, channels, err := hgVisionPixels(mat)
	if err != nil || channels != 4 {
		return hgErrDecode
	}
	for i := 0; i < len(data); i += 4 {
		alpha := float64(data[i+3]) / 255
		if alpha == 1 || (alpha == 0 && restore) {
			continue
		}
		scale := alpha
		if restore {
			scale = 1 / alpha
		}
		data[i], data[i+1], data[i+2] = hgByte(float64(data[i])*scale), hgByte(float64(data[i+1])*scale),
			hgByte(float64(data[i+2])*scale)
	}
	return nil
}

// hgApplyVisionRecipe 保留 scan-v1 的原照明增益、颜色与灰度处理。
func hgApplyVisionRecipe(mat *gocv.Mat, mode string, strength float64, flatten bool) error {
	width, height := mat.Cols(), mat.Rows()
	imageBytes, channels, err := hgVisionPixels(mat)
	if err != nil {
		return err
	}
	paper := mode == "document" || mode == "exam" || mode == "gray" || mode == "bw"
	var field [64]float64
	if paper {
		field = hgVisionLightField(imageBytes, width, height, channels)
	}
	for y := range height {
		for x := range width {
			i := (y*width + x) * channels
			b, g, r := float64(imageBytes[i]), float64(imageBytes[i+1]), float64(imageBytes[i+2])
			luma := hgVisionLuma(b, g, r)
			chroma := max(r, g, b) - min(r, g, b)
			switch {
			case paper:
				fx, fy := hgFieldCoordinate(x, width), hgFieldCoordinate(y, height)
				col, row := min(6, int(fx)), min(6, int(fy))
				xf, yf := fx-float64(col), fy-float64(row)
				top := (1-xf)*field[row*8+col] + xf*field[row*8+col+1]
				bottom := (1-xf)*field[(row+1)*8+col] + xf*field[(row+1)*8+col+1]
				background := (1-yf)*top + yf*bottom
				protection := max(0, 1-chroma/48) * min(1, max(0, (luma-64)/100))
				lift := max(0, min(250-max(r, g, b), luma*min(.30, max(0, 240/max(background, 100)-1))*strength*protection))
				r, g, b = r+lift, g+lift, b+lift
				if mode == "gray" {
					g = hgVisionLuma(b, g, r)
					r, b = g, g
				}
				if mode == "bw" {
					g = 255
					if luma < max(35, min(235, background-8-(1-strength)*32)) {
						g = 0
					}
					r, b = g, g
				}
			case mode == "photo" && strength > 0:
				lift := strength * 10 * math.Sin(luma*math.Pi/255) * (1 - chroma/255)
				r, g, b = r+lift, g+lift, b+lift
			}
			if channels == 4 && (flatten || paper) {
				alpha := float64(imageBytes[i+3]) / 255
				white := 255 * (1 - alpha)
				b, g, r = b*alpha+white, g*alpha+white, r*alpha+white
				imageBytes[i+3] = 255
			}
			imageBytes[i], imageBytes[i+1], imageBytes[i+2] = hgByte(b), hgByte(g), hgByte(r)
		}
	}
	return nil
}

func hgVisionLuma(b, g, r float64) float64 { return .0722*b + .7152*g + .2126*r }
func hgByte(value float64) byte            { return byte(math.Round(max(0, min(255, value)))) }
func hgFieldCoordinate(value, dimension int) float64 {
	return max(0, min(7, 8*(float64(value)/float64(dimension)-1.0/16)))
}

func hgVisionLightField(data []byte, width, height, channels int) [64]float64 {
	var field [64]float64
	for row := range 8 {
		for col := range 8 {
			var hist [256]int
			count := 0
			for dy := range 12 {
				y := min(height-1, (row*24+2*dy+1)*height/192)
				for dx := range 12 {
					x := min(width-1, (col*24+2*dx+1)*width/192)
					i := (y*width + x) * channels
					b, g, r := float64(data[i]), float64(data[i+1]), float64(data[i+2])
					if max(r, g, b)-min(r, g, b) > 32 || (channels == 4 && data[i+3] < 241) {
						continue
					}
					hist[hgByte(hgVisionLuma(b, g, r))]++
					count++
				}
			}
			field[row*8+col] = 240
			if count >= 12 {
				cumulative := 0
				for value, hits := range hist {
					cumulative += hits
					if cumulative > int(float64(count-1)*.84) {
						field[row*8+col] = float64(value)
						break
					}
				}
			}
		}
	}
	return field
}

func hgWriteImage(path string, extension gocv.FileExt, mat gocv.Mat) error {
	var buffer *gocv.NativeByteBuffer
	var err error
	if extension == gocv.JPEGFileExt {
		buffer, err = gocv.IMEncodeWithParams(extension, mat, []int{gocv.IMWriteJpegQuality, 94})
	} else {
		buffer, err = gocv.IMEncode(extension, mat)
	}
	if err != nil {
		return err
	}
	defer buffer.Close()
	if buffer.Len() < 1 || buffer.Len() > wire.HGMaxResultBytes {
		return hgErrPixels
	}
	return os.WriteFile(path, buffer.GetBytes(), 0600)
}

// hgOCRVisionPage 在等比纸面上调用 Tesseract 生成 PDF 图像和不可见 Unicode 文字层。
func hgOCRVisionPage(mat gocv.Mat, page hgVisionOutputPage, maximumPPI int, target string) (string, error) {
	ppi := min(maximumPPI, int(math.Floor(max(float64(mat.Cols())*72/page.pw, float64(mat.Rows())*72/page.ph))))
	if ppi < 70 {
		return "", errors.New("源像素不足以准备 OCR 纸面")
	}
	w := int(math.Round(page.pw * float64(ppi) / 72))
	h := int(math.Round(page.ph * float64(ppi) / 72))
	if !hgCheckVisionSize(w, h) {
		return "", hgErrPixels
	}
	three := mat
	if mat.Channels() == 4 {
		three = gocv.NewMat()
		defer three.Close()
		if err := gocv.CvtColor(mat, &three, gocv.ColorBGRAToBGR); err != nil {
			return "", err
		}
	}
	background := gocv.NewMatWithSizeFromScalar(gocv.NewScalar(255, 255, 255, 0), h, w, gocv.MatTypeCV8UC3)
	defer background.Close()
	scale := min(1.0, float64(w)/float64(three.Cols()), float64(h)/float64(three.Rows()))
	dw := max(1, int(math.Round(float64(three.Cols())*scale)))
	dh := max(1, int(math.Round(float64(three.Rows())*scale)))
	resized := gocv.NewMat()
	defer resized.Close()
	if err := gocv.Resize(three, &resized, image.Pt(dw, dh), 0, 0, gocv.InterpolationArea); err != nil {
		return "", err
	}
	region := background.Region(image.Rect((w-dw)/2, (h-dh)/2, (w-dw)/2+dw, (h-dh)/2+dh))
	defer region.Close()
	if err := resized.CopyTo(&region); err != nil {
		return "", err
	}
	input := target + ".png"
	if err := hgWriteImage(input, gocv.PNGFileExt, background); err != nil {
		return "", err
	}
	defer os.Remove(input)
	if _, err := hgCommandOutput("tesseract", input, target, "-l", "chi_sim+eng", "--dpi", strconv.Itoa(ppi), "pdf"); err != nil {
		return "", err
	}
	return target + ".pdf", nil
}

func hgCopyVisionResult(source, destination string) error {
	r, err := os.Open(source)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.Create(destination)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(r, wire.HGMaxResultBytes+1))
	err = errors.Join(err, w.Close())
	if n > wire.HGMaxResultBytes {
		return hgErrPixels
	}
	return err
}
