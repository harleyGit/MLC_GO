package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"errors"
	"testing"
	"time"
)

func TestHGPrivateSKUIdentityMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 102)
	s := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	actor, seller, shop, category := util.GenerateBusinessID("PS_ADMIN"), util.GenerateBusinessID("PS_OWNER"), util.GenerateBusinessID("PS_SHOP"), util.GenerateBusinessID("PS_CAT")
	key := util.GenerateBusinessID("PS_REQ")
	image := "https://example.invalid/" + key + ".jpg"
	var productID string
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		remove := func(query string, args ...any) {
			if _, err := db.ExecContext(clean, query, args...); err != nil {
				t.Error(err)
			}
		}
		if productID != "" {
			for _, query := range []string{q.HGCommerceFixtureRemoveProjectionSQL, q.HGCommerceFixtureRemoveOfferSQL, q.HGCommerceFixtureRemoveStockByProductSQL,
				q.HGCommerceFixtureRemoveIdentitySQL, q.HGCommerceFixtureRemoveSKUSQL, q.HGCommerceFixtureRemoveVersionSQL, q.HGCommerceFixtureRemoveProductSQL} {
				remove(query, productID)
			}
			remove(q.HGCommerceFixtureRemovePublishKeySQL, shop, key)
		}
		remove(q.HGCommerceFixtureRemoveMediaSQL, seller, image)
		remove(q.HGCommerceFixtureRemoveTemplateSQL, category)
		remove(q.HGCommerceFixtureRemoveAdminAuditSQL, actor, category)
		remove(q.HGCommerceFixtureRemoveCategorySQL, category)
		remove(q.HGCommerceFixtureRemoveMerchantSQL, shop)
	})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(q.HGCommerceFixtureMerchantSQL, shop, seller, "私有规格集成店铺")
	exec(q.HGCommerceFixtureCategorySQL, category, "私有规格集成类目")
	exec(q.HGCommerceFixtureMediaSQL, seller, image, key)
	write := HGTemplateWrite{CategoryID: category, ProductType: HGPhysical, ExpectedVersion: 1, Rules: &HGCategoryRules{
		AllowCustomDimension: true, Bindings: []HGTemplateBinding{
			{Rule: HGAttributeDefinition{ID: "certification", Kind: "compliance", Hidden: true, Required: true}},
			{Rule: HGAttributeDefinition{ID: "material", Kind: "basic", Filterable: true}},
			{Rule: HGAttributeDefinition{ID: "color", Kind: "sale", Filterable: true, AllowCustom: true, MaxValues: 4}, OptionPolicy: "whitelist", OptionIDs: []string{"blue", "white"}},
		},
	}}
	publish := func(input HGTemplateWrite) uint32 {
		t.Helper()
		compiled, err := s.HGWriteTemplate(ctx, actor, input, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.HGWriteTemplate(ctx, actor, HGTemplateWrite{CategoryID: category, ProductType: HGPhysical, ExpectedVersion: compiled.Version}, true)
		if err != nil {
			t.Fatal(err)
		}
		return compiled.Version
	}
	firstVersion := publish(write)
	draft := HGDraftInput{CategoryID: category, ProductType: HGPhysical, Title: "稳定 SKU 集成商品", ImageURLs: []string{image}, TemplateVersion: firstVersion,
		Attributes: []HGAttributeValue{{AttributeID: "material", Values: []string{"wood"}}, {AttributeID: "certification", Values: []string{"内部备案夹具"}}},
		CustomSpecs: &HGCustomSpecConfig{Dimensions: []HGCustomSpecDimension{{ID: "dim_style", Name: "包装款式"}},
			Values: []HGCustomSpecValue{{AttributeID: "dim_style", ID: "cv_box", Label: "礼盒"}, {AttributeID: "color", ID: "cv_cloud", Label: "夜蓝", CanonicalID: "blue"}}},
		SKUs: []HGSKUInput{{PriceCent: 399, InitialStock: 12, ImageURL: image, SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: "cv_cloud"}, {AttributeID: "dim_style", ValueID: "cv_box"}}}},
	}
	product, err := s.HGCreateDraft(ctx, seller, key, draft)
	if err != nil {
		t.Fatal(err)
	}
	productID = product.ProductID
	if product.CustomSpecs == nil || len(product.CustomSpecs.Values) != 2 || len(product.SKUs) != 1 {
		t.Fatalf("续编须回填实际私有规格：%+v", product)
	}
	skuID := product.SKUs[0].SKUID
	write.ExpectedVersion = firstVersion
	secondVersion := publish(write)
	draft.ExpectedVersion = product.Version
	draft.SKUs[0].SpecPairs[0].ValueID = "white"
	if _, err = s.HGEditDraft(ctx, seller, productID, draft); !errors.Is(err, ErrHGTemplateChanged) {
		t.Fatalf("版本落后时改变规格应提示升级：%v", err)
	}
	draft.TemplateVersion = secondVersion
	draft.SKUs[0].SpecPairs[0].ValueID = "cv_cloud"
	draft.CustomSpecs.Values[1].Label = "午夜蓝"
	product, err = s.HGEditDraft(ctx, seller, productID, draft)
	if err != nil || product.SKUs[0].SKUID != skuID {
		t.Fatalf("升级与重命名仍沿用SKU ID：%+v %v", product, err)
	}
	if err = s.HGSubmit(ctx, seller, productID, product.Version); err != nil {
		t.Fatal(err)
	}
	if err = s.HGReview(ctx, actor, productID, true, "", product.Version+1); err != nil {
		t.Fatal(err)
	}
	if err = s.HGSetSale(ctx, seller, productID, product.Version+2, true); err != nil {
		t.Fatal(err)
	}
	opts, err := s.HGPublicSKUOptions(ctx, seller, productID)
	if err != nil || len(opts.Dimensions) != 2 || opts.SKUs[0].ID != skuID || !opts.SKUs[0].Available {
		t.Fatalf("详情必须恢复私有维度及真实可售库存：%+v %v", opts, err)
	}
	summary, err := s.HGSummary(ctx, seller, productID)
	if err != nil || len(summary.AttributeDisplay) != 1 || summary.AttributeDisplay[0].Values[0] != "木材" {
		t.Fatalf("合规属性不得出现在买家详情：%+v %v", summary, err)
	}
	page, err := s.HGSearchProducts(ctx, category, HGPhysical, "", "material=wood|metal,color=blue")
	if err != nil || len(page.List) != 1 || page.List[0].MatchedSKUID != skuID {
		t.Fatalf("基础属性与私有颜色的标准映射需同时命中：%+v %v", page, err)
	}
	page, err = s.HGSearchProducts(ctx, category, HGPhysical, "", "material=metal,color=blue")
	if err != nil || len(page.List) != 0 {
		t.Fatalf("不符合基础属性时不可返回：%+v %v", page, err)
	}
}
