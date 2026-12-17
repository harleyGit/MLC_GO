//go:build scan_opencv

package main

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type hgVisionPDFWriter struct {
	sink    io.Writer // 隔离输出卷上的 PDF 字节流。
	written int64     // 已写实体字节，也是下一个 PDF 对象的偏移。
	err     error     // 第一次 I/O 或体积错误后停止为结果添加内容。
}

func (w *hgVisionPDFWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.written+int64(len(data)) > wire.HGMaxResultBytes {
		w.err = hgErrPixels
		return 0, w.err
	}
	n, err := w.sink.Write(data)
	w.written += int64(n)
	w.err = err
	return n, err
}

func (w *hgVisionPDFWriter) hgText(format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// hgWriteVisionPDF 逐页流式嵌入 JPEG；等比放在正确物理尺寸的 PDF 点数页面上。
func hgWriteVisionPDF(destination string, pages []hgVisionOutputPage) error {
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	pdf := &hgVisionPDFWriter{sink: file}
	offsets := make([]int64, 3+len(pages)*3)
	start := func(id int) {
		offsets[id] = pdf.written
		pdf.hgText("%d 0 obj\n", id)
	}
	pdf.hgText("%%PDF-1.4\n")
	start(1)
	pdf.hgText("<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	start(2)
	children := make([]string, 0, len(pages))
	for index := range pages {
		children = append(children, fmt.Sprintf("%d 0 R", 3+index*3))
	}
	pdf.hgText("<< /Type /Pages /Count %d /Kids [%s] >>\nendobj\n", len(pages), strings.Join(children, " "))
	for index, page := range pages {
		id := 3 + index*3
		start(id)
		pdf.hgText("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Image %d 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			page.pw, page.ph, id+1, id+2)
		start(id + 1)
		if err := hgWritePDFImage(pdf, page); err != nil {
			return errors.Join(err, file.Close())
		}
		scale := min(page.pw/float64(page.w), page.ph/float64(page.h))
		width, height := float64(page.w)*scale, float64(page.h)*scale
		drawing := fmt.Sprintf("q\n%.2f 0 0 %.2f %.2f %.2f cm\n/Image Do\nQ\n", width, height, (page.pw-width)/2, (page.ph-height)/2)
		start(id + 2)
		pdf.hgText("<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(drawing), drawing)
	}
	xref := pdf.written
	pdf.hgText("xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		pdf.hgText("%010d 00000 n \n", offset)
	}
	pdf.hgText("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return errors.Join(pdf.err, file.Close())
}

func hgWritePDFImage(pdf *hgVisionPDFWriter, page hgVisionOutputPage) error {
	file, err := os.Open(page.file)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	pdf.hgText("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n",
		page.w, page.h, info.Size())
	if _, err := io.Copy(pdf, file); err != nil {
		return err
	}
	pdf.hgText("\nendstream\nendobj\n")
	return pdf.err
}
