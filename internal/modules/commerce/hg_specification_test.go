package commerce

import (
	"MLC_GO/internal/response/hgerrors"
	"errors"
	"strconv"
	"testing"
)

func TestHGStructuredSKUIdentityAndValidation(t *testing.T) {
	color := HGAttributeDefinition{ID: "color", Name: "颜色", Kind: "sale", InputType: "color_select", Required: true, MaxValues: 3, Options: []HGAttributeOption{{ID: "black", Label: "黑色"}, {ID: "white", Label: "白色"}}}
	size := HGAttributeDefinition{ID: "size", Name: "尺码", Kind: "sale", InputType: "multi_select", Required: true, MaxValues: 3, Options: []HGAttributeOption{{ID: "m", Label: "M"}, {ID: "l", Label: "L"}}}
	attr := HGAttributeDefinition{ID: "fabric", Name: "材质", Kind: "basic", InputType: "text", Required: true}
	template := HGCategoryTemplate{Attributes: []HGAttributeDefinition{attr, color, size}}
	input := HGDraftInput{
		Attributes: []HGAttributeValue{{AttributeID: "fabric", Values: []string{"棉"}}},
		SKUs: []HGSKUInput{
			{SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: "black"}, {AttributeID: "size", ValueID: "m"}}},
			{SpecPairs: []HGSpecPair{{AttributeID: "size", ValueID: "l"}, {AttributeID: "color", ValueID: "white"}}},
		},
	}
	display, rows, err := hgBuildStructuredVersion(input, template)
	if err != nil || len(rows) != 2 || len(display) != 1 || rows[1].Specs["颜色"] != "白色" {
		t.Fatalf("允许保留非完整矩阵，按模板产生显示快照：%+v %+v %v", display, rows, err)
	}
	a, errA := HGGenerateSpecHash(input.SKUs[0].SpecPairs)
	b, errB := HGGenerateSpecHash([]HGSpecPair{input.SKUs[0].SpecPairs[1], input.SKUs[0].SpecPairs[0]})
	if errA != nil || errB != nil || a != b {
		t.Fatalf("规格哈希随输入顺序变化：%x %x %v %v", a, b, errA, errB)
	}
	input.SKUs[1].SpecPairs = input.SKUs[0].SpecPairs
	if _, _, err = hgBuildStructuredVersion(input, template); hgerrors.Resolve(err).Code != hgerrors.HGMallSKUCombinationDuplicate {
		t.Fatalf("重复组合未拒绝：%v", err)
	}
	input.Attributes = nil
	if _, _, err = hgBuildStructuredVersion(input, template); !errors.Is(err, ErrHGAttributeRequired) {
		t.Fatalf("缺少必填参数未拒绝：%v", err)
	}
	if _, result, err := hgBuildStructuredVersion(HGDraftInput{SKUs: []HGSKUInput{{}}}, HGCategoryTemplate{}); err != nil || len(result) != 1 || len(result[0].Pairs) != 0 {
		t.Fatalf("无销售维度的默认 SKU：%+v %v", result, err)
	}
}

// BenchmarkHGStructuredMatrix500 测量最大发布矩阵的纯 Go 验证和哈希构建，不含 I/O。
func BenchmarkHGStructuredMatrix500(b *testing.B) {
	template := HGCategoryTemplate{}
	for dim, count := range []int{5, 5, 5, 4, 1} {
		a := HGAttributeDefinition{ID: "spec" + strconv.Itoa(dim), Name: "规格" + strconv.Itoa(dim), Kind: "sale", InputType: "multi_select", Required: true, MaxValues: count}
		for index := range count {
			n := strconv.Itoa(index)
			a.Options = append(a.Options, HGAttributeOption{ID: "v" + n, Label: "选项" + n})
		}
		template.Attributes = append(template.Attributes, a)
	}
	input := HGDraftInput{SKUs: make([]HGSKUInput, 500)}
	for i := range input.SKUs {
		cursor := i
		for dim, modulus := range []int{5, 5, 5, 4, 1} {
			input.SKUs[i].SpecPairs = append(input.SKUs[i].SpecPairs, HGSpecPair{AttributeID: template.Attributes[dim].ID, ValueID: "v" + strconv.Itoa(cursor%modulus)})
			cursor /= modulus
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, rows, err := hgBuildStructuredVersion(input, template); err != nil || len(rows) != 500 {
			b.Fatalf("500 款 SKU 验证失败：%d %v", len(rows), err)
		}
	}
}
