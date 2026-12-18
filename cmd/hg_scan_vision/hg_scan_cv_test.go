//go:build scan_opencv

package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"testing"

	"gocv.io/x/gocv"
)

func TestHGScanCVNativeExamPreservesInk(t *testing.T) {
	if !hgOpenCVSelfCheck() {
		t.Fatal("真实 GoCV 透视、方向与灰度/二值化自检未通过")
	}
	const w, h = 320, 400
	mat := gocv.NewMatWithSize(h, w, gocv.MatTypeCV8UC3)
	defer mat.Close()
	pixels, err := mat.DataPtrUint8()
	if err != nil {
		t.Fatal(err)
	}
	for y := range h {
		for x := range w {
			i := (w*y + x) * 3
			paper := byte(225)
			if x < 145 {
				paper = 150
			}
			pixels[i], pixels[i+1], pixels[i+2] = paper, paper, paper
			if y == 120 && x >= 45 && x <= 60 {
				pixels[i], pixels[i+1], pixels[i+2] = 112, 112, 112 // 阴影内的单像素铅笔线。
			}
			if y == 122 && x == 81 {
				pixels[i], pixels[i+1], pixels[i+2] = 38, 45, 198 // 红笔小点。
			}
		}
	}
	strength := .45
	page := wire.HGScanPage{Mode: "exam", Strength: &strength}
	if err := hgApplyCVVisionRecipe(&mat, page, false); err != nil {
		t.Fatal(err)
	}
	if red := mat.GetVecbAt(122, 81); red[0] != 38 || red[1] != 45 || red[2] != 198 {
		t.Fatalf("彩色笔迹发生变化：%v", red)
	}
	shadow := mat.GetVecbAt(110, 50)[0]
	ink := mat.GetVecbAt(120, 50)[0]
	if shadow <= 163 || int(shadow)-int(ink) < 38 {
		t.Fatalf("去阴影或铅笔线对比不满足样张预期：纸面 %d，笔迹 %d", shadow, ink)
	}
}
