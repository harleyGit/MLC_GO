package commerce

import (
	cfg "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// hgCommerceLocalDB 只在任务显式允许的本机 debug 下连接 MySQL。
func hgCommerceLocalDB(t *testing.T, minimum uint64) (*sql.DB, context.Context) {
	t.Helper()
	if os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" {
		t.Skip("仅在获准本机 debug 库验证商品发布")
	}
	if os.Getenv("SERVER_ENV") != "debug" {
		t.Fatal("集成验收只能在显式 debug 进程运行")
	}
	dir := os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR")
	if dir == "" {
		dir = "../../../config"
	}
	t.Setenv("MLC_CONFIG_DIR", dir)
	if err := cfg.LoadConfig("debug"); err != nil {
		t.Fatal("本机 debug 配置不可用")
	}
	config, err := cfg.GetMySQLConfig()
	if err != nil || (config.Host != "127.0.0.1" && config.Host != "localhost") {
		t.Fatal("拒绝连接未知或非本机 MySQL")
	}
	db, err := sql.Open("mysql", (&mysql.Config{User: config.User, Passwd: config.Password, Net: "tcp", Addr: config.Host + ":" + config.Port, DBName: config.Database, ParseTime: true, Loc: time.UTC}).FormatDSN())
	if err != nil {
		t.Fatal("无法装配本机 debug 数据库")
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	var version uint64
	var dirty bool
	if err = db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || dirty || version < minimum {
		t.Fatalf("发布数据库迁移不符合约束：version=%d dirty=%t", version, dirty)
	}
	return db, ctx
}

func TestHGStructuredPublishLifecycle(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 97)
	seller, shop := util.GenerateBusinessID("PSKU_TEST_SELL"), util.GenerateBusinessID("PSKU_TEST_SHOP")
	reviewer, category := util.GenerateBusinessID("PSKU_TEST_ADMIN"), util.GenerateBusinessID("PSKU_TEST_CAT")
	key := util.GenerateBusinessID("PSKU_TEST_KEY")
	image := "https://example.invalid/" + key + ".jpg"
	var product string
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		write := func(query string, args ...any) {
			if _, err := db.ExecContext(clean, query, args...); err != nil {
				t.Errorf("清理本次测试行：%v", err)
			}
		}
		if product == "" {
			_ = db.QueryRowContext(clean, q.HGCommerceFixtureFindDraftSQL, shop, key).Scan(&product)
		}
		if product != "" {
			write(q.HGCommerceFixtureRemoveInboxSQL, product)
			write(q.HGCommerceFixtureRemoveBanSQL, product)
			write(q.HGCommerceFixtureRemoveProjectionSQL, product)
			write(q.HGCommerceFixtureRemoveOfferSQL, product)
			write(q.HGCommerceFixtureRemoveStockAuditSQL, product, seller)
			write(q.HGCommerceFixtureRemoveStockByProductSQL, product)
			write(q.HGCommerceFixtureRemoveIdentitySQL, product)
			write(q.HGCommerceFixtureRemoveSKUSQL, product)
			write(q.HGCommerceFixtureRemoveVersionSQL, product)
			write(q.HGCommerceFixtureRemovePublishKeySQL, shop, key)
			write(q.HGCommerceFixtureRemoveProductSQL, product)
		}
		write(q.HGCommerceFixtureRemoveMediaSQL, seller, image)
		write(q.HGCommerceFixtureRemoveTemplateSQL, category)
		write(q.HGCommerceFixtureRemoveCategorySQL, category)
		write(q.HGCommerceFixtureRemoveMerchantSQL, shop)
	})
	mustWrite := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(q.HGCommerceFixtureMerchantSQL, shop, seller, "商品 SKU 隔离验收")
	mustWrite(q.HGCommerceFixtureCategorySQL, category, "规格模板隔离类目")
	mustWrite(q.HGCommerceFixtureMediaSQL, seller, image, "integration-only")
	service := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	page, err := service.HGPublishCategories(ctx, seller, "")
	if err != nil || len(page.List) == 0 {
		t.Fatalf("获取真实发布类目失败：%v", err)
	}
	old, err := service.HGTemplate(ctx, reviewer, category, HGPhysical, 0, true)
	if err != nil || old.Version != 1 || !old.Published {
		t.Fatalf("普通叶子类目没有默认模板：%+v %v", old, err)
	}
	template, err := service.HGWriteTemplate(ctx, reviewer, HGTemplateWrite{CategoryID: category, ProductType: HGPhysical, ExpectedVersion: old.Version, Attributes: []HGAttributeDefinition{
		{ID: "brand", Name: "品牌", Kind: "basic", InputType: "text", Required: true},
		{ID: "color", Name: "颜色", Kind: "sale", InputType: "multi_select", Required: true, MaxValues: 2, Options: []HGAttributeOption{{ID: "black", Label: "黑色"}, {ID: "white", Label: "白色"}}},
	}}, false)
	if err != nil || template.Published {
		t.Fatalf("保存平台模板失败：%+v %v", template, err)
	}
	template, err = service.HGWriteTemplate(ctx, reviewer, HGTemplateWrite{CategoryID: category, ProductType: HGPhysical, ExpectedVersion: template.Version}, true)
	if err != nil || !template.Published {
		t.Fatalf("发布平台模板失败：%+v %v", template, err)
	}
	input := HGDraftInput{CategoryID: category, ProductType: HGPhysical, TemplateVersion: template.Version,
		Title: "测试商品", Description: "两行说明\n第二行", ImageURLs: []string{image},
		Attributes: []HGAttributeValue{{AttributeID: "brand", Values: []string{"测试品牌"}}},
		SKUs:       []HGSKUInput{{SKUCode: "BLACK", PriceCent: 1999, InitialStock: 7, SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: "black"}}, ImageURL: image}},
	}
	draft, err := service.HGCreateDraft(ctx, seller, key, input)
	product = draft.ProductID
	if err != nil || product == "" || len(draft.SKUs) != 1 || draft.SKUs[0].Specs["颜色"] != "黑色" {
		t.Fatalf("创建带模板 SKU 草稿：%+v %v", draft, err)
	}
	again, err := service.HGCreateDraft(ctx, seller, key, input)
	if err != nil || again.ProductID != product {
		t.Fatalf("幂等重放失败：%+v %v", again, err)
	}
	if _, err = service.HGDetail(ctx, reviewer, product, "mine"); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("跨店商品详情应拒绝：%v", err)
	}
	if err = service.HGSubmit(ctx, seller, product, draft.Version); err != nil {
		t.Fatal(err)
	}
	if err = service.HGReview(ctx, seller, product, true, "", draft.Version+1); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("禁止自审：%v", err)
	}
	if err = service.HGReview(ctx, reviewer, product, true, "", draft.Version+1); err != nil {
		t.Fatal(err)
	}
	if err = service.HGSetSale(ctx, seller, product, draft.Version+2, true); err != nil {
		t.Fatal(err)
	}
	summary, err := service.HGSummary(ctx, reviewer, product)
	if err != nil || summary.SKUCount != 1 || summary.ShopName == "" || len(summary.SKUs) != 0 {
		t.Fatalf("详情摘要持有 SKU 矩阵或缺少投影：%+v %v", summary, err)
	}
	pageProducts, err := service.HGList(ctx, reviewer, "", "public", category)
	if err != nil || len(pageProducts.List) != 1 || pageProducts.List[0].SKUCount != 1 {
		t.Fatalf("列表读模型或类目筛选失败：%+v %v", pageProducts, err)
	}
	options, err := service.HGPublicSKUOptions(ctx, reviewer, product)
	if err != nil || len(options.SKUs) != 1 || !options.SKUs[0].Available ||
		options.DefaultSKUID != draft.SKUs[0].SKUID || len(options.Dimensions) != 1 || options.Dimensions[0].Values[0].Label != "黑色" {
		t.Fatalf("公开规格矩阵不匹配：%+v %v", options, err)
	}
	offers, err := service.HGOffers(ctx, seller, product)
	if err != nil || len(offers.Items) != 1 || offers.Items[0].Available != 7 {
		t.Fatalf("核验新 SKU 初始库存失败：%+v %v", offers, err)
	}
	price, stock := int64(2799), int64(5)
	batch := HGOfferBatch{ProductID: product, ExpectedVersion: offers.ProductVersion, Reason: "隔离库存盘点",
		Items: []HGOfferPatch{{SKUID: offers.Items[0].SKUID, OfferVersion: offers.Items[0].OfferVersion, PriceCent: &price, Available: &stock, StockVersion: offers.Items[0].StockVersion}}}
	if err = service.HGBatchOffers(ctx, seller, batch); err != nil {
		t.Fatal(err)
	}
	if err = service.HGBatchOffers(ctx, seller, batch); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("过期的独立改价不可重放：%v", err)
	}
	input.ExpectedVersion, input.Title = offers.ProductVersion+1, "另一商品标题"
	input.SKUs = append(input.SKUs, HGSKUInput{PriceCent: 1499, SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: "white"}}})
	updated, err := service.HGEditDraft(ctx, seller, product, input)
	if err != nil || len(updated.SKUs) != 2 || updated.SKUs[0].SKUID != draft.SKUs[0].SKUID {
		t.Fatalf("规格编辑没有保留 SKU ID：%+v %v", updated, err)
	}
	online, err := service.HGDetail(ctx, reviewer, product, "public")
	if err != nil || online.Title != draft.Title || len(online.SKUs) != 1 || len(online.Attributes) != 0 {
		t.Fatalf("编辑后不应覆盖或泄露线上快照：%+v %v", online, err)
	}
	if err = service.HGSubmit(ctx, seller, product, updated.Version); err != nil {
		t.Fatal(err)
	}
	if err = service.HGReview(ctx, reviewer, product, true, "", updated.Version+1); err != nil {
		t.Fatal(err)
	}
	offers, err = service.HGOffers(ctx, seller, product)
	if err != nil || len(offers.Items) != 2 || offers.Items[0].Available != stock || offers.Items[0].PriceCent != price {
		t.Fatalf("新审核版本覆盖独立库存或价格：%+v %v", offers, err)
	}
	summary, err = service.HGSummary(ctx, reviewer, product)
	if err != nil || summary.SKUCount != 2 || summary.MinPriceCent != 1499 || summary.MaxPriceCent != price {
		t.Fatalf("SKU 新版本发布后的价格投影不匹配：%+v %v", summary, err)
	}
	current := summary.Version
	if err = service.repo.HGProjectCatalogEvent(ctx, product, "test-event-current", current); err != nil {
		t.Fatal(err)
	}
	if err = service.repo.HGProjectCatalogEvent(ctx, product, "test-event-old", current-1); err != nil {
		t.Fatal(err)
	}
	if err = service.repo.HGProjectCatalogEvent(ctx, product, "test-event-current", current); err != nil {
		t.Fatal(err)
	}
	var inboxVersion uint64
	var inboxID string
	if err = db.QueryRowContext(ctx, q.HGCommerceInboxReadSQL, product).Scan(&inboxVersion, &inboxID); err != nil || inboxVersion != current || inboxID != "test-event-current" {
		t.Fatalf("重复或乱序事件覆盖当前商品投影水位：%d %s %v", inboxVersion, inboxID, err)
	}
	if err = service.HGBanProduct(ctx, reviewer, product, "测试隔离商品封禁"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.HGPublicSKUOptions(ctx, reviewer, product); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("封禁商品仍可查询规格：%v", err)
	}
	if _, err = HGNewOrderStore(db).HGPreview(ctx, reviewer, HGReserveRequest{ProductID: product, SKUID: draft.SKUs[0].SKUID, Quantity: 1, AddressID: "unused", ExpectedCent: price, RequestID: "ban-preview"}); !errors.Is(err, ErrHGStock) {
		t.Fatalf("封禁商品仍可试算下单：%v", err)
	}
}
