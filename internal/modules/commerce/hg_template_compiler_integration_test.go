package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"errors"
	"testing"
	"time"
)

func TestHGCompiledTemplateInheritanceMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 101)
	s := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	actor, parent, child := util.GenerateBusinessID("TADMIN"), util.GenerateBusinessID("TPARENT"), util.GenerateBusinessID("TCHILD")
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range []string{child, parent} {
			for _, query := range []string{q.HGCommerceFixtureRemoveTemplateSQL, q.HGCommerceFixtureRemoveCategorySQL} {
				if _, err := db.ExecContext(clean, query, id); err != nil {
					t.Error(err)
				}
			}
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminAuditSQL, actor, id); err != nil {
				t.Error(err)
			}
		}
	})
	for _, request := range []HGCategoryRequest{{CategoryID: parent, Name: "编译父模板"}, {CategoryID: child, ParentID: parent, Name: "编译子模板"}} {
		if _, err := s.HGCreateCategory(ctx, actor, request); err != nil {
			t.Fatal(err)
		}
	}
	forced := HGTemplateBinding{Rule: HGAttributeDefinition{ID: "certification", Kind: "compliance", Required: true, Forced: true, Hidden: true}}
	binding := HGTemplateBinding{Rule: HGAttributeDefinition{ID: "color", Kind: "sale", MaxValues: 5, Filterable: true},
		OptionPolicy: "whitelist", OptionIDs: []string{"white", "black"}}
	parentReq := HGTemplateWrite{CategoryID: parent, ProductType: HGPhysical, ExpectedVersion: 1, Rules: &HGCategoryRules{Bindings: []HGTemplateBinding{binding, forced}}}
	saved, err := s.HGWriteTemplate(ctx, actor, parentReq, false)
	if err != nil {
		t.Fatalf("保存父类目模板：%v", err)
	}
	publish := func(target HGCategoryTemplate) {
		t.Helper()
		published, err := s.HGWriteTemplate(ctx, actor, HGTemplateWrite{CategoryID: target.CategoryID,
			ProductType: target.ProductType, ExpectedVersion: target.Version}, true)
		if err != nil || !published.Published {
			t.Fatalf("发布模板：%+v %v", published, err)
		}
	}
	publish(saved)
	childReq := HGTemplateWrite{CategoryID: child, ProductType: HGPhysical, ExpectedVersion: 1, Rules: &HGCategoryRules{ExcludeIDs: []string{"certification"}}}
	if _, err = s.HGValidateTemplatePreview(ctx, actor, childReq); !errors.Is(err, ErrHGTemplateInvalid) {
		t.Fatalf("不得排除强制合规字段：%v", err)
	}
	childReq.Rules.ExcludeIDs = nil
	childReq.Rules.Bindings = []HGTemplateBinding{{Rule: HGAttributeDefinition{ID: "weight", Kind: "fulfillment", Unit: "g"}}}
	childSaved, err := s.HGWriteTemplate(ctx, actor, childReq, false)
	if err != nil || len(childSaved.Attributes) != 3 || childSaved.Attributes[1].ID != "color" || len(childSaved.Attributes[1].Options) != 2 {
		t.Fatalf("子模板需继承合规及受限颜色：%+v %v", childSaved, err)
	}
	publish(childSaved)
	parentReq.ExpectedVersion = saved.Version
	parentReq.Rules.Bindings[0].OptionIDs = []string{"blue"}
	newParent, err := s.HGWriteTemplate(ctx, actor, parentReq, false)
	if err != nil {
		t.Fatal(err)
	}
	publish(newParent)
	oldChild, err := s.HGTemplate(ctx, actor, child, HGPhysical, childSaved.Version, true)
	if err != nil || len(oldChild.Attributes[1].Options) != 2 {
		t.Fatalf("父模板改版不得改变历史子模板：%+v %v", oldChild, err)
	}
	childReq.ExpectedVersion = childSaved.Version
	next, err := s.HGValidateTemplatePreview(ctx, actor, childReq)
	if err != nil || len(next.Attributes[1].Options) != 1 || next.Attributes[1].Options[0].ID != "blue" {
		t.Fatalf("显式编译应吸收最新父规则：%+v %v", next, err)
	}
	history, err := s.HGTemplateHistory(ctx, actor, parent, HGPhysical, 0)
	if err != nil || len(history.List) != 2 || history.List[0].Version != newParent.Version {
		t.Fatalf("历史版本不完整：%+v %v", history, err)
	}
}
