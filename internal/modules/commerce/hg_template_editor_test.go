package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	hgpermission "MLC_GO/internal/pkg/permission"
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const hgEditorTestCategory = "CAT_TEMPLATE_TEST"

// hgTemplateTestGrants 模拟独立授权，不连 IAM 服务；未列出的编码默认拒绝。
type hgTemplateTestGrants map[hgpermission.HGPermission]bool

func (g hgTemplateTestGrants) HasAssetPermission(_ context.Context, _ string, code string) (bool, error) {
	return g[hgpermission.HGPermission(code)], nil
}

func hgNewEditorTestService(t *testing.T, grants hgTemplateTestGrants) (*HGService, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		_ = db.Close()
	})
	return HGNewService(HGNewRepository(db), grants), mock
}

func hgExpectEditorWrite(mock sqlmock.Sqlmock, version, revision uint32, published bool) {
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceTemplateCategoryLockSQL).WithArgs(hgEditorTestCategory).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(hgEditorTestCategory))
	mock.ExpectQuery(q.HGCommerceTemplateLatestSQL).WithArgs(hgEditorTestCategory, HGPhysical).
		WillReturnRows(sqlmock.NewRows([]string{"version", "published", "attributes", "rules", "hash", "draft_revision"}).
			AddRow(version, published, `[]`, `{"bindings":[]}`, nil, revision))
}

func hgExpectEmptyParentLayers(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(q.HGCommerceTemplateLayersSQL).WithArgs(hgEditorTestCategory, HGPhysical, false, hgEditorTestCategory).
		WillReturnRows(sqlmock.NewRows([]string{"category", "version", "attributes", "rules"}))
}

func TestHGTemplateDraftRevisionsAndHistoricalCopy(t *testing.T) {
	ctx := context.Background()
	service, mock := hgNewEditorTestService(t, hgTemplateTestGrants{
		hgpermission.HGMallTemplateUpdate: true, hgpermission.HGMallTemplateRestore: true,
	})
	revision := uint32(0)
	input := HGTemplateWrite{CategoryID: hgEditorTestCategory, ProductType: HGPhysical, ExpectedVersion: 3, ExpectedRevision: &revision,
		Rules: &HGCategoryRules{Bindings: []HGTemplateBinding{}, DisableSaleDimensions: true}}
	hgExpectEditorWrite(mock, 3, 0, true)
	hgExpectEmptyParentLayers(mock)
	mock.ExpectQuery(q.HGCommerceTemplateMaxVersionSQL).WithArgs(hgEditorTestCategory, HGPhysical).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	mock.ExpectExec(q.HGCommerceTemplateDraftInsertSQL).WithArgs(hgEditorTestCategory, HGPhysical, 4, []byte(`[]`), "editor", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(q.HGCommerceTemplateUsageDeleteSQL).WithArgs(hgEditorTestCategory, HGPhysical, false).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	got, err := service.HGWriteTemplate(ctx, "editor", input, false)
	if err != nil || got.Version != 4 || got.DraftRevision != 1 || got.Published || !got.DisableSaleDimensions {
		t.Fatalf("应从冻结版本创建新草稿：%+v %v", got, err)
	}
	input.ExpectedVersion, revision = 4, 1
	hgExpectEditorWrite(mock, 4, 1, false)
	hgExpectEmptyParentLayers(mock)
	mock.ExpectExec(q.HGCommerceTemplateDraftUpdateSQL).WithArgs([]byte(`[]`), sqlmock.AnyArg(), hgEditorTestCategory, HGPhysical, 4, 1).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(q.HGCommerceTemplateUsageDeleteSQL).WithArgs(hgEditorTestCategory, HGPhysical, false).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	got, err = service.HGWriteTemplate(ctx, "editor", input, false)
	if err != nil || got.Version != 4 || got.DraftRevision != 2 {
		t.Fatalf("保存同一草稿应只递增修订号：%+v %v", got, err)
	}
	for _, oldRevision := range []*uint32{&revision, nil} {
		stale := input
		stale.ExpectedRevision = oldRevision
		hgExpectEditorWrite(mock, 4, 2, false)
		mock.ExpectRollback()
		if _, err = service.HGWriteTemplate(ctx, "editor", stale, false); !errors.Is(err, ErrHGTemplateChanged) {
			t.Fatalf("过期版本及仅版本旧客户端都不能覆盖新草稿：%v", err)
		}
	}
	revision, input.RestoreFromVersion = 2, 3
	hgExpectEditorWrite(mock, 4, 2, false)
	mock.ExpectQuery(q.HGCommerceTemplateRestoreSourceSQL).WithArgs(hgEditorTestCategory, HGPhysical, 3).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	hgExpectEmptyParentLayers(mock)
	mock.ExpectQuery(q.HGCommerceTemplateMaxVersionSQL).WithArgs(hgEditorTestCategory, HGPhysical).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(5)) // 跳过商品继承快照。
	mock.ExpectExec(q.HGCommerceTemplateDraftInsertSQL).WithArgs(hgEditorTestCategory, HGPhysical, 6, []byte(`[]`), "editor", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(q.HGCommerceTemplateUsageDeleteSQL).WithArgs(hgEditorTestCategory, HGPhysical, false).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	got, err = service.HGWriteTemplate(ctx, "editor", input, false)
	if err != nil || got.Version != 6 || got.DraftRevision != 1 || got.Published {
		t.Fatalf("恢复应保留已有版本并产生新草稿：%+v %v", got, err)
	}
}

func TestHGTemplatePublishBindsRevisionAndOnlineDiff(t *testing.T) {
	ctx := context.Background()
	service, mock := hgNewEditorTestService(t, hgTemplateTestGrants{hgpermission.HGMallTemplatePublish: true})
	old := HGCategoryTemplate{CategoryID: hgEditorTestCategory, ProductType: HGPhysical, Version: 3, Published: true, Attributes: []HGAttributeDefinition{}}
	fingerprint, err := hgPublishedTemplateFingerprint(&old)
	if err != nil {
		t.Fatal(err)
	}
	revision := uint32(2)
	input := HGTemplateWrite{CategoryID: hgEditorTestCategory, ProductType: HGPhysical,
		ExpectedVersion: 4, ExpectedRevision: &revision, ExpectedPublishedFingerprint: fingerprint}
	hgExpectOnline := func(version uint32) {
		mock.ExpectQuery(q.HGCommerceTemplateLayersSQL).WithArgs(hgEditorTestCategory, HGPhysical, true, hgEditorTestCategory).
			WillReturnRows(sqlmock.NewRows([]string{"category", "version", "attributes", "rules"}).
				AddRow(hgEditorTestCategory, version, `[]`, `{"bindings":[]}`))
	}
	hgExpectEditorWrite(mock, 4, 2, false)
	hgExpectOnline(2)
	mock.ExpectRollback()
	if _, err = service.HGWriteTemplate(ctx, "publisher", input, true); !errors.Is(err, ErrHGTemplateChanged) {
		t.Fatalf("差异基线已变化时拒绝发布：%v", err)
	}
	hgExpectEditorWrite(mock, 4, 2, false)
	hgExpectOnline(3)
	hgExpectEmptyParentLayers(mock)
	mock.ExpectQuery(q.HGCommerceTemplateCurrentSQL).WithArgs(hgEditorTestCategory, HGPhysical).
		WillReturnRows(sqlmock.NewRows([]string{"version", "published", "attributes", "rules", "hash"}).
			AddRow(3, true, `[]`, `{"bindings":[]}`, nil))
	mock.ExpectExec(q.HGCommerceTemplatePublishAdminSQL).WithArgs("publisher", hgEditorTestCategory, HGPhysical, 4).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for _, published := range []bool{false, true} {
		mock.ExpectExec(q.HGCommerceTemplateUsageDeleteSQL).WithArgs(hgEditorTestCategory, HGPhysical, published).
			WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectExec(q.HGInsertIAMAudit).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	got, err := service.HGWriteTemplate(ctx, "publisher", input, true)
	if err != nil || !got.Published || got.Version != 4 || got.DraftRevision != 2 {
		t.Fatalf("发布应冻结确认过的草稿修订：%+v %v", got, err)
	}
	hgExpectEditorWrite(mock, 4, 2, true)
	mock.ExpectRollback()
	if _, err = service.HGWriteTemplate(ctx, "publisher", input, true); err != nil {
		t.Fatalf("发布请求重试不应重复写入：%v", err)
	}
}

func TestHGTemplatePermissionSeparation(t *testing.T) {
	service := HGNewService(nil, hgTemplateTestGrants{hgpermission.HGMallTemplateUpdate: true})
	ctx := context.Background()
	request := HGTemplateWrite{CategoryID: hgEditorTestCategory, ProductType: HGPhysical, RestoreFromVersion: 1}
	var checks []error
	_, err := service.HGReadTemplateEditor(ctx, "editor", hgEditorTestCategory, HGPhysical)
	checks = append(checks, err)
	_, err = service.HGTemplateHistory(ctx, "editor", hgEditorTestCategory, HGPhysical, 0)
	checks = append(checks, err)
	_, err = service.HGValidateTemplatePreview(ctx, "editor", request)
	checks = append(checks, err)
	_, err = service.HGWriteTemplate(ctx, "editor", request, false)
	checks = append(checks, err)
	_, err = service.HGWriteTemplate(ctx, "editor", request, true)
	checks = append(checks, err)
	for i, got := range checks {
		if !errors.Is(got, ErrHGForbidden) {
			t.Fatalf("缺少独立授权的操作 %d 不应读取或改写数据库：%v", i, got)
		}
	}
}

func TestHGTemplateFrozenOptionsAfterDictionaryDisable(t *testing.T) {
	binding := HGTemplateBinding{Rule: HGAttributeDefinition{ID: "color", Kind: "sale", MaxValues: 3},
		OptionPolicy: "whitelist", OptionIDs: []string{"blue", "white"}}
	options := []HGStandardAttributeOption{{ID: "blue", Label: "蓝", Hex: "#438BFA"}, {ID: "white", Label: "白"}}
	original, err := hgCompileBinding(binding, HGAttributeLibraryItem{DataType: "enum", Name: "颜色", Options: options})
	if err != nil {
		t.Fatal(err)
	}
	_, err = hgCompileBinding(binding, HGAttributeLibraryItem{DataType: "enum", Name: "颜色", Options: options[:1]})
	var field *hgTemplateConfigError
	if !errors.As(err, &field) || field.issue.AttributeID != "color" || field.issue.Field != "hgOptionsText" {
		t.Fatalf("停用标准值后新草稿白名单校验应定位到颜色：%v", err)
	}
	if value, ok := original.hgLabel("white"); !ok || value != "白" {
		t.Fatalf("已发布定义必须仍能解释停用值：%q %t", value, ok)
	}
}

func TestHGTemplateSKUConstraintsAndDisplayGroup(t *testing.T) {
	attrs := []HGAttributeDefinition{
		{ID: "brand", Name: "品牌", Kind: "basic", InputType: "text", DisplayGroup: "基础信息"},
		{ID: "color", Name: "颜色", Kind: "sale", InputType: "multi_select", MaxValues: 2,
			Options: []HGAttributeOption{{ID: "black", Label: "黑"}, {ID: "blue", Label: "蓝"}}},
		{ID: "size", Name: "容量", Kind: "sale", InputType: "multi_select", MaxValues: 3,
			Options: []HGAttributeOption{{ID: "s", Label: "128 GB"}, {ID: "m", Label: "256 GB"}, {ID: "l", Label: "512 GB"}}},
	}
	template := HGCategoryTemplate{Attributes: attrs, MinSaleDimensions: 2, MaxSKUCount: 6, RequireCompleteMatrix: true}
	draft := HGDraftInput{Attributes: []HGAttributeValue{{AttributeID: "brand", Values: []string{"示例"}}}}
	for _, color := range attrs[1].Options {
		for _, size := range attrs[2].Options {
			n := int64(len(draft.SKUs))
			draft.SKUs = append(draft.SKUs, HGSKUInput{PriceCent: 10000 + n, InitialStock: n + 1,
				SpecPairs: []HGSpecPair{{AttributeID: "color", ValueID: color.ID}, {AttributeID: "size", ValueID: size.ID}}})
		}
	}
	display, rows, err := hgBuildStructuredVersion(draft, template)
	if err != nil || len(rows) != 6 || rows[5].Price != 10005 || rows[5].Stock != 6 || len(display) != 1 || display[0].Group != "基础信息" {
		t.Fatalf("正式 SKU 和详情分组未按模板生成：%+v %+v %v", display, rows, err)
	}
	draft.SKUs = draft.SKUs[:5]
	if _, _, err := hgBuildStructuredVersion(draft, template); !errors.Is(err, ErrHGAttributeInvalid) {
		t.Fatalf("完整矩阵规则应拒绝缺失组合：%v", err)
	}
	draft.SKUs = []HGSKUInput{{PriceCent: 10000, InitialStock: 1}}
	if _, _, err := hgBuildStructuredVersion(draft, template); !errors.Is(err, ErrHGAttributeRequired) {
		t.Fatalf("最少维度应阻止无规格提交：%v", err)
	}
	if _, _, err := hgBuildStructuredVersion(draft, HGCategoryTemplate{Attributes: attrs[:1], DisableSaleDimensions: true}); err != nil {
		t.Fatalf("禁用销售维度应保留可售的默认 SKU：%v", err)
	}
}

func TestHGTemplateEditorRejectsMissingHistorySource(t *testing.T) {
	service, mock := hgNewEditorTestService(t, hgTemplateTestGrants{
		hgpermission.HGMallTemplateUpdate: true, hgpermission.HGMallTemplateRestore: true,
	})
	revision := uint32(2)
	input := HGTemplateWrite{CategoryID: hgEditorTestCategory, ProductType: HGPhysical,
		ExpectedVersion: 4, ExpectedRevision: &revision, RestoreFromVersion: 3}
	hgExpectEditorWrite(mock, 4, 2, false)
	mock.ExpectQuery(q.HGCommerceTemplateRestoreSourceSQL).WithArgs(hgEditorTestCategory, HGPhysical, 3).
		WillReturnRows(sqlmock.NewRows([]string{"version"}))
	mock.ExpectRollback()
	if _, err := service.HGWriteTemplate(context.Background(), "editor", input, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("未知历史来源不能分配新版本：%v", err)
	}
}

func TestHGFormalOrderRejectsChangedTemplateSKUPrice(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	req := HGReserveRequest{ProductID: "PRODUCT_TEST", SKUID: "SKU_BLUE", Quantity: 2, ExpectedCent: 18000, RequestID: "REQ_PRICE_TEST"}
	const buyer = "BUYER_TEST"
	replay := func() {
		mock.ExpectQuery(q.HGCommerceOrderReplaySQL).WithArgs(buyer, req.RequestID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "request_hash"}))
	}
	replay()
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceBuyerLockSQL).WithArgs(buyer).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(buyer))
	mock.ExpectQuery(q.HGCommerceOrderProductLockSQL).WithArgs(req.ProductID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	replay()
	mock.ExpectQuery(q.HGCommerceOrderQuoteSQL).WithArgs(req.SKUID, req.ProductID).
		WillReturnRows(sqlmock.NewRows([]string{"merchant", "title", "sku_code", "specs", "price", "available"}).
			AddRow("SHOP_TEST", "测试商品", "BLUE", `{"颜色":"蓝"}`, 9900, 7))
	mock.ExpectQuery(q.HGCommerceCheckoutLimitSQL).WithArgs(buyer).
		WillReturnRows(sqlmock.NewRows([]string{"at_limit"}).AddRow(false))
	mock.ExpectRollback()
	store := &HGOrderStore{db: db}
	reservation := &hgFormalReservation{req: HGFormalOrderRequest{HGReserveRequest: req, PurchaseType: "single"}}
	if _, err = store.hgReserve(context.Background(), buyer, req, hgRequestHash(req), reservation); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("正式结算须按线上 SKU 最新单价计价并在价格变化时停止预占：%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
