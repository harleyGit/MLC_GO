package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"encoding/json"
	"errors"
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
	mock.ExpectExec(q.HGCommerceWorkspaceWriteSQL).WithArgs(uint64(0), "$.basic", data, uint64(0), "SHOP_A", "", uint32(3)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	_, err = s.HGWritePublishWorkspace(context.Background(), "operator", "", HGPublishWorkspaceWrite{ExpectedRevision: 3, Section: "basic", Data: data})
	if !errors.Is(err, ErrHGConflict) {
		t.Fatalf("工作稿旧修订不能覆盖新修订：%v", err)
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
