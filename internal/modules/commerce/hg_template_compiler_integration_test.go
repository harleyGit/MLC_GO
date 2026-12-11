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
	db, ctx := hgCommerceLocalDB(t, 113)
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

	// 新工作台接管同一类目的旧版本，不改变历史读取与商品公开模板入口。
	editor, err := s.HGReadTemplateEditor(ctx, actor, child, HGPhysical)
	if err != nil || len(editor.Path) != 2 || editor.Path[0].ID != parent || len(editor.Inherited) != 2 ||
		editor.Latest.Version != childSaved.Version || !hgValidTemplateFingerprint(editor.PublishedFingerprint) {
		t.Fatalf("工作台应同时读取父链、可编辑版本及线上差异基线：%+v %v", editor, err)
	}
	revision := editor.Latest.DraftRevision
	childReq.ExpectedRevision = &revision
	firstDraft, err := s.HGWriteTemplate(ctx, actor, childReq, false)
	if err != nil || firstDraft.Published || firstDraft.Version <= childSaved.Version || firstDraft.DraftRevision != 1 {
		t.Fatalf("编辑旧发布版应创建新的可续编草稿：%+v %v", firstDraft, err)
	}
	childReq.ExpectedVersion, revision = firstDraft.Version, firstDraft.DraftRevision
	childReq.Rules.Bindings[0].Rule.DisplayGroup = "包装与配送"
	childReq.Rules.Bindings[0].Defaults = &[]string{} // 清空默认值可通过落库后的重新编译。
	secondDraft, err := s.HGWriteTemplate(ctx, actor, childReq, false)
	if err != nil || secondDraft.Version != firstDraft.Version || secondDraft.DraftRevision != 2 {
		t.Fatalf("同一草稿多次保存不能消耗发布版本：%+v %v", secondDraft, err)
	}
	if _, err = s.HGWriteTemplate(ctx, actor, childReq, false); !errors.Is(err, ErrHGTemplateChanged) {
		t.Fatalf("原修订不能覆盖并发保存：%v", err)
	}
	revision = secondDraft.DraftRevision
	if _, err = s.HGWriteTemplate(ctx, actor, HGTemplateWrite{CategoryID: child, ProductType: HGPhysical,
		ExpectedVersion: secondDraft.Version, ExpectedRevision: &revision, ExpectedPublishedFingerprint: editor.PublishedFingerprint}, true); err != nil {
		t.Fatalf("发布指定草稿修订：%v", err)
	}
	if oldChild, err = s.HGTemplate(ctx, actor, child, HGPhysical, childSaved.Version, true); err != nil || len(oldChild.Attributes[1].Options) != 2 {
		t.Fatalf("后续发布不得改写旧版本的可选值：%+v %v", oldChild, err)
	}
	childReq.RestoreFromVersion = childSaved.Version
	restored, err := s.HGWriteTemplate(ctx, actor, childReq, false)
	if err != nil || restored.Published || restored.Version <= secondDraft.Version || restored.DraftRevision != 1 {
		t.Fatalf("历史版本应复制为独立草稿：%+v %v", restored, err)
	}
}
