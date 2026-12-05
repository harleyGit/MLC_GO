package commerce

import (
	"errors"
	"testing"
)

func TestHGCustomSpecsAndConditionalAttributes(t *testing.T) {
	color := HGAttributeDefinition{ID: "color", Name: "颜色", Kind: "sale", InputType: "multi_select", Required: true,
		MaxValues: 5, AllowCustom: true, Options: []HGAttributeOption{{ID: "blue", Label: "蓝色"}}}
	network := HGAttributeDefinition{ID: "network", Name: "网络", Kind: "basic", InputType: "select", Options: []HGAttributeOption{{ID: "5g", Label: "5G"}}}
	predicate := &HGAttributePredicate{AttributeID: "network", Operator: "eq", Value: "5g"}
	band := HGAttributeDefinition{ID: "band", Name: "频段", Kind: "compliance", InputType: "text", Hidden: true,
		Conditions: &HGAttributeConditions{VisibleWhen: predicate, RequiredWhen: predicate}}
	template := HGCategoryTemplate{AllowCustomDimension: true, Attributes: []HGAttributeDefinition{color, network, band}}
	if !hgValidTemplateAttributes(template.Attributes) {
		t.Fatal("合法的显隐条件不能被拒绝")
	}
	draft := HGDraftInput{
		Attributes: []HGAttributeValue{{AttributeID: "network", Values: []string{"5g"}}},
		CustomSpecs: &HGCustomSpecConfig{Dimensions: []HGCustomSpecDimension{{ID: "dim_package", Name: "包装款式"}},
			Values: []HGCustomSpecValue{{AttributeID: "color", ID: "cv_cloud", Label: "远峰蓝", CanonicalID: "blue"},
				{AttributeID: "dim_package", ID: "cv_box", Label: "礼盒"}}},
		SKUs: []HGSKUInput{{SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: "cv_cloud"},
			{AttributeID: "dim_package", ValueID: "cv_box"}}}},
	}
	if _, _, err := hgBuildStructuredVersion(draft, template); !errors.Is(err, ErrHGAttributeRequired) {
		t.Fatalf("按条件必填时不可漏填：%v", err)
	}
	draft.Attributes = append(draft.Attributes, HGAttributeValue{AttributeID: "band", Values: []string{"N78"}})
	display, first, err := hgBuildStructuredVersion(draft, template)
	if err != nil || len(display) != 2 || !display[1].Hidden || len(first) != 1 || len(first[0].FilterPairs) != 3 {
		t.Fatalf("私有规格、映射和隐藏展示快照：%+v %+v %v", display, first, err)
	}
	draft.CustomSpecs.Values[0].Label = "午夜蓝"
	draft.CustomSpecs.Dimensions[0].Name = "礼盒类型"
	_, second, err := hgBuildStructuredVersion(draft, template)
	if err != nil || second[0].Hash != first[0].Hash {
		t.Fatalf("更名不可改变 SKU 身份：%+v %v", second, err)
	}
	draft.Attributes = draft.Attributes[1:]
	if _, _, err = hgBuildStructuredVersion(draft, template); !errors.Is(err, ErrHGAttributeInvalid) {
		t.Fatalf("隐藏值不能写入或触发其它属性：%v", err)
	}
	network.Conditions = &HGAttributeConditions{VisibleWhen: &HGAttributePredicate{AttributeID: "band", Operator: "eq", Value: "N78"}}
	if hgValidTemplateAttributes([]HGAttributeDefinition{network, band}) {
		t.Fatal("编译必须拒绝循环条件")
	}
}
