//go:build scan_opencv

package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"image"
	"math"

	"gocv.io/x/gocv"
)

// hgCVVisionLightField 在小图做闭运算及平滑。专业参数增加估计分辨率，
// 再以较宽尺度约束高密度文字块中的背景低估。两种配方均不创建整页光照 Mat。
func hgCVVisionLightField(gray gocv.Mat, field *gocv.Mat, professional bool) error {
	edge := 768
	if professional {
		edge = 1024
	}
	scale := min(1.0, float64(edge)/float64(max(gray.Cols(), gray.Rows())))
	w := max(2, int(math.Round(float64(gray.Cols())*scale)))
	h := max(2, int(math.Round(float64(gray.Rows())*scale)))
	if err := gocv.Resize(gray, field, image.Pt(w, h), 0, 0, gocv.InterpolationArea); err != nil {
		return err
	}
	radius := max(1, int(math.Round(float64(min(w, h))*.015)))
	if !professional {
		return hgSmoothVisionField(*field, field, radius)
	}
	wide := gocv.NewMat()
	defer wide.Close()
	if err := hgSmoothVisionField(*field, &wide, radius*2); err != nil {
		return err
	}
	if err := hgSmoothVisionField(*field, field, radius); err != nil {
		return err
	}
	finePixels, err := field.DataPtrUint8()
	if err != nil {
		return err
	}
	widePixels, err := wide.DataPtrUint8()
	if err != nil {
		return err
	}
	for i, v := range widePixels {
		finePixels[i] = byte(max(int(finePixels[i]), int(v)-22))
	}
	return nil
}

// hgSmoothVisionField 去掉小尺度暗特征后，填充连续的低频光照场。
func hgSmoothVisionField(src gocv.Mat, dst *gocv.Mat, radius int) error {
	kernel := gocv.GetStructuringElement(gocv.MorphRect, image.Pt(2*radius+1, 2*radius+1))
	defer kernel.Close()
	if err := gocv.MorphologyEx(src, dst, gocv.MorphClose, kernel); err != nil {
		return err
	}
	return gocv.GaussianBlur(*dst, dst, image.Point{}, max(.8, float64(radius)*.8), 0, gocv.BorderDefault)
}

// hgApplyCVVisionRecipe 对应 Web hg_scan_enhance.js；参数已针对 scan-cv-v1 校验。
// 灰度、背景估计、选择性锐化与二值化使用同样的像素尺度，BGR(A) 只在此处适配。
func hgApplyCVVisionRecipe(mat *gocv.Mat, page wire.HGScanPage, flatten bool) error {
	params, ok := wire.HGResolveScanEnhancement(page.Mode, page.Enhancement)
	if !ok {
		return hgErrDecode
	}
	data, channels, err := hgVisionPixels(mat)
	if err != nil {
		return err
	}
	width, height := mat.Cols(), mat.Rows()
	paper := wire.HGScanPaperMode(page.Mode)
	if channels == 4 && (paper || flatten) {
		hgFlattenVisionPixels(data)
	}
	sharpen := *params.Sharpen
	if page.Mode == "original" || (page.Mode == "photo" && sharpen == 0 && params.Brightness == 0 && params.Contrast == 0) {
		return nil
	}
	gray := gocv.NewMat()
	defer gray.Close()
	conversion := gocv.ColorBGRToGray
	if channels == 4 {
		conversion = gocv.ColorBGRAToGray
	}
	if err := gocv.CvtColor(*mat, &gray, conversion); err != nil {
		return err
	}
	field := gocv.NewMat()
	defer field.Close()
	var background []byte
	fieldWidth, fieldHeight := 1, 1
	strength := *page.Strength
	if paper && strength != 0 {
		if err := hgCVVisionLightField(gray, &field, params.Profile == "professional"); err != nil {
			return err
		}
		background, err = field.DataPtrUint8()
		if err != nil {
			return err
		}
		fieldWidth, fieldHeight = field.Cols(), field.Rows()
	}
	soft := gocv.NewMat()
	defer soft.Close()
	var smooth []byte
	if sharpen != 0 {
		sigma := max(.5, min(1.6, float64(max(width, height))/1800))
		size := 5
		if sigma <= .9 {
			size = 3
		}
		if err := gocv.GaussianBlur(gray, &soft, image.Pt(size, size), sigma, 0, gocv.BorderDefault); err != nil {
			return err
		}
		smooth, err = soft.DataPtrUint8()
		if err != nil {
			return err
		}
	}
	light, err := gray.DataPtrUint8()
	if err != nil {
		return err
	}
	exam := page.Mode == "exam"
	mono := page.Mode == "gray" || page.Mode == "bw"
	inkLimit := .55
	if exam {
		inkLimit = .8
	}
	for y, pixel, i := 0, 0, 0; y < height; y++ {
		fy := float64(y*(fieldHeight-1)) / float64(height-1)
		row := int(fy)
		lower := min(row+1, fieldHeight-1)
		dy := fy - float64(row)
		for x := 0; x < width; x, pixel, i = x+1, pixel+1, i+channels {
			b, g, r := int(data[i]), int(data[i+1]), int(data[i+2])
			high, low := max(r, g, b), min(r, g, b)
			protect := hgClampVisionUnit(1 - float64(high-low)/36)
			if channels == 4 {
				protect *= float64(data[i+3]) / 255
			}
			value := float64(light[pixel])
			var delta float64
			if background != nil {
				fx := float64(x*(fieldWidth-1)) / float64(width-1)
				col := int(fx)
				right := min(col+1, fieldWidth-1)
				dx := fx - float64(col)
				above := (1-dx)*float64(background[row*fieldWidth+col]) + dx*float64(background[row*fieldWidth+right])
				below := (1-dx)*float64(background[lower*fieldWidth+col]) + dx*float64(background[lower*fieldWidth+right])
				base := (1-dy)*above + dy*below
				gain := max(0, min(.45, 240/max(base, 32)-1))
				ink := hgClampVisionUnit((value-64)/105) * (1 - inkLimit*hgClampVisionUnit((base-value)/32))
				delta = value * gain * strength * ink * protect
			}
			if smooth != nil {
				edge := value - float64(smooth[pixel])
				if math.Abs(edge) >= 3 {
					adjusted := max(-9, min(9, edge*sharpen))
					if !mono {
						adjusted *= protect
					}
					delta += adjusted
				}
			}
			delta += 24*params.Brightness + .22*params.Contrast*(value-128)
			if mono {
				adjusted := hgByte(value + delta)
				if page.Mode == "bw" {
					light[pixel] = adjusted
				}
				data[i], data[i+1], data[i+2] = adjusted, adjusted, adjusted
			} else {
				adjusted := int(math.Floor(.5 + max(float64(-low), min(float64(255-high), delta))))
				data[i], data[i+1], data[i+2] = byte(b+adjusted), byte(g+adjusted), byte(r+adjusted)
			}
		}
	}
	if page.Mode != "bw" {
		return nil
	}
	mask := gocv.NewMat()
	defer mask.Close()
	block := max(3, min(61, int(math.Round(float64(min(width, height))*.031))|1))
	if err := gocv.AdaptiveThreshold(gray, &mask, 255, gocv.AdaptiveThresholdGaussian, gocv.ThresholdBinary, block, 9); err != nil {
		return err
	}
	binary, err := mask.DataPtrUint8()
	if err != nil {
		return err
	}
	for pixel, value := range binary {
		i := pixel * channels
		data[i], data[i+1], data[i+2] = value, value, value
	}
	return nil
}

func hgClampVisionUnit(value float64) float64 { return max(0, min(1, value)) }

// hgFlattenVisionPixels 将经过校正的 BGRA 背景合成白色，再做亮度计算。
func hgFlattenVisionPixels(data []byte) {
	for i := 0; i < len(data); i += 4 {
		if data[i+3] == 255 {
			continue
		}
		alpha := float64(data[i+3]) / 255
		white := 255 * (1 - alpha)
		data[i], data[i+1], data[i+2] = hgByte(float64(data[i])*alpha+white),
			hgByte(float64(data[i+1])*alpha+white), hgByte(float64(data[i+2])*alpha+white)
		data[i+3] = 255
	}
}
