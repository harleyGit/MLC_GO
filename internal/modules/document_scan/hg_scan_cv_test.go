package documentscan

import (
	"bytes"
	"strings"
	"testing"
)

// 新版入队使用明确配方；旧作业不能通过新参数改变同一幂等键的语义。
func TestHGScanCVRecipeSnapshot(t *testing.T) {
	page := `{"inputId":"50000000-0000-4000-8000-000000000001","sourcePage":1,"revision":7,
		"orientedWidth":1200,"orientedHeight":800,"rotation":0,"mode":"exam","strength":0.45,"paper":"A4"}`
	makeRequest := func(pipeline, page string) []byte {
		return []byte(`{"operation":"render","pipeline":"` + pipeline + `","pages":[` + page +
			`],"output":{"format":"png","ppi":300,"ocr":false}}`)
	}
	with := func(settings string) string {
		return strings.TrimSuffix(page, "}") + `,"enhancement":` + settings + "}"
	}

	old, err := hgDecodeScanJob(makeRequest("scan-v1", page))
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot, oldHash, _, _ := hgScanSnapshot(old)
	if bytes.Contains(oldSnapshot, []byte(`"enhancement"`)) || bytes.Contains(oldSnapshot, []byte(`"paperMm"`)) {
		t.Fatalf("旧任务快照不应加入新版字段")
	}
	cv, err := hgDecodeScanJob(makeRequest("scan-cv-v1", page))
	if err != nil {
		t.Fatal(err)
	}
	_, cvHash, _, _ := hgScanSnapshot(cv)
	equivalent, err := hgDecodeScanJob(makeRequest("scan-cv-v1", with(`{"sharpen":0.2,"brightness":-0.0,"contrast":0,"profile":"standard"}`)))
	if err != nil {
		t.Fatal(err)
	}
	_, equivalentHash, _, _ := hgScanSnapshot(equivalent)
	professional, err := hgDecodeScanJob(makeRequest("scan-cv-v1", with(`{"profile":"professional"}`)))
	if err != nil {
		t.Fatal(err)
	}
	_, professionalHash, _, _ := hgScanSnapshot(professional)
	if cvHash != equivalentHash || cvHash == oldHash || cvHash == professionalHash {
		t.Fatal("配方版本、有效参数和规范化默认值未正确参与幂等快照")
	}
	if _, err := hgDecodeScanJob(makeRequest("scan-v1", with(`null`))); err == nil {
		t.Fatal("旧版请求接受了新版参数")
	}
	for _, invalid := range []string{`{"brightness":1.1}`, `{"sharpen":-0.2}`, `{"profile":"unknown"}`} {
		if _, err := hgDecodeScanJob(makeRequest("scan-cv-v1", with(invalid))); err == nil {
			t.Fatalf("接受了无效的配方：%s", invalid)
		}
	}
	for _, custom := range []string{`"custom","paperMm":[150,240]`, `"custom","paperMm":[24,240]`, `"custom","paperMm":[150]`} {
		spec, err := hgDecodeScanJob(makeRequest("scan-cv-v1", strings.Replace(page, `"A4"`, custom, 1)))
		if custom == `"custom","paperMm":[150,240]` {
			if err != nil || len(spec.Pages[0].PaperMM) != 2 {
				t.Fatalf("合法的纸型没有随请求快照保存：%v", err)
			}
		} else if err == nil {
			t.Fatalf("接受了无效的纸型：%s", custom)
		}
	}
}
