package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGPublishWorkspaceRejectsStaleRevision(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := HGNewService(HGNewRepository(db), nil)
	data := json.RawMessage(`{"title":"未完成商品"}`)
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceMerchantSQL).WithArgs("operator").
		WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}).AddRow("SHOP_A"))
	mock.ExpectQuery(q.HGCommerceWorkspaceReadSQL).WithArgs("SHOP_A", "").
		WillReturnRows(sqlmock.NewRows([]string{"revision", "base_version", "sections"}).AddRow(4, 0, `{"basic":{"title":"新版"}}`))
	mock.ExpectRollback()
	_, err = s.HGWritePublishWorkspace(context.Background(), "operator", "", HGPublishWorkspaceWrite{ExpectedRevision: 3, Section: "basic", Data: data})
	if !errors.Is(err, ErrHGConflict) {
		t.Fatalf("工作稿旧修订不能覆盖新修订：%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGPublishWorkspaceReplacesSectionsTogether(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceMerchantSQL).WithArgs("operator").
		WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}).AddRow("SHOP_A"))
	mock.ExpectQuery(q.HGCommerceWorkspaceReadSQL).WithArgs("SHOP_A", "").
		WillReturnRows(sqlmock.NewRows([]string{"revision", "base_version", "sections"}).
			AddRow(4, 0, `{"basic":{"title":"原有","subtitle":"应移除"},"category":{"id":"CAT_A"},"skus":{"edits":[1,2]}}`))
	mock.ExpectExec(q.HGCommerceWorkspaceWriteSQL).
		WithArgs(`{"basic":{"title":"新版"},"category":{"id":"CAT_A"},"skus":{"edits":[]}}`, uint64(0), "SHOP_A", "", uint32(4)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	got, err := HGNewService(HGNewRepository(db), nil).HGWritePublishWorkspace(context.Background(), "operator", "",
		HGPublishWorkspaceWrite{ExpectedRevision: 4, Sections: map[string]json.RawMessage{
			"basic": json.RawMessage(`{"title":"新版"}`), "skus": json.RawMessage(`{"edits":[]}`),
		}})
	if err != nil || got.Revision != 5 {
		t.Fatalf("批次合并应保留其它分段，且仅推进一个修订号：%+v %v", got, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGPublishWorkspaceRejectsUnknownProduct(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := HGNewService(HGNewRepository(db), nil)
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceOwnerLockSQL).WithArgs("CPRD_OTHER", "operator").
		WillReturnRows(sqlmock.NewRows([]string{"merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version"}))
	mock.ExpectRollback()
	_, err = s.HGWritePublishWorkspace(context.Background(), "operator", "CPRD_OTHER",
		HGPublishWorkspaceWrite{Section: "basic", Data: json.RawMessage(`{"title":"未完成商品"}`)})
	if !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("不能编辑不属于当前店铺的商品工作稿：%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGPublishDocumentUsesAuthorizedImageReferences(t *testing.T) {
	d := HGDraftInput{Title: "示例商品", ProductType: HGPhysical, ImageURLs: []string{"/gallery.jpg"},
		Presentation: &HGProductPresentation{SchemaVersion: 1, Delivery: &HGProductDelivery{DispatchRegion: "示例地区", DispatchDays: 2},
			Document: &HGProductDocument{SchemaVersion: 1, Gap: 8, Blocks: []HGProductDetailBlock{
				{ID: "BLOCK-1", Type: "image", Props: HGProductBlockProps{ImageURL: "/cover.jpg"}},
				{ID: "BLOCK-2", Type: "image", Props: HGProductBlockProps{ImageURL: "/cover.jpg"}},
			}},
		},
	}
	urls, err := hgValidatePresentation(d)
	if err != nil || len(urls) != 2 || urls[0] != "/cover.jpg" || urls[1] != "/gallery.jpg" {
		t.Fatalf("装修引用需要稳定去重后交给归属校验：%v %v", urls, err)
	}
	d.Presentation.Document.Blocks[0].Type = "iframe"
	if _, err := hgValidatePresentation(d); !errors.Is(err, ErrHGInvalid) {
		t.Fatalf("未登记的装修类型不能进入商品快照：%v", err)
	}
}

func TestHGPublishValidationReportsSKUFieldWithoutWriting(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommerceMerchantSQL).WithArgs("operator").
		WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}).AddRow("SHOP_A"))
	mock.ExpectRollback()
	draft := HGDraftInput{CategoryID: "CAT_A", ProductType: HGPhysical, TemplateVersion: 2, Title: "商品测试",
		ImageURLs: []string{"/fixture.jpg"}, SKUs: []HGSKUInput{{PriceCent: 0}}}
	result, err := HGNewService(HGNewRepository(db), nil).HGValidatePublishDraft(context.Background(), "operator", "", draft)
	if err != nil || result.Valid || len(result.Issues) != 1 || result.Issues[0].Path != "skus[0].priceCent" ||
		!strings.Contains(result.Issues[0].Message, "单买价") {
		t.Fatalf("预检应返回 SKU 价格字段，不创建任何商品：%+v %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
