package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGPublishedSKUImagesUseOnlyReferencedRenditions(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := HGNewService(HGNewRepository(db), nil)
	mock.ExpectBegin()
	mock.ExpectQuery(q.HGCommercePublicOneSQL).WithArgs("CPRD_TEST").
		WillReturnRows(sqlmock.NewRows([]string{"id", "product", "merchant", "category", "audit", "sale", "version", "draft", "published"}).
			AddRow(1, "CPRD_TEST", "SHOP_TEST", "CAT_TEST", "APPROVED", "ON_SHELF", 6, 4, 4))
	mock.ExpectQuery(q.HGCommerceVersionTemplateSQL).WithArgs("CPRD_TEST", uint64(4)).
		WillReturnRows(sqlmock.NewRows([]string{"category", "product_type", "template"}).AddRow("CAT_TEST", HGPhysical, 2))
	mock.ExpectQuery(q.HGCommerceTemplateVersionSQL).WithArgs("CAT_TEST", HGPhysical, uint32(2)).
		WillReturnRows(sqlmock.NewRows([]string{"version", "published", "attributes", "rules", "hash"}).
			AddRow(2, true, `[{"attributeId":"color","name":"颜色","kind":"sale","inputType":"multi_select"}]`, nil, nil))
	mock.ExpectQuery(q.HGCommercePresentationSelectionSQL).WithArgs("CPRD_TEST", uint64(4)).
		WillReturnRows(sqlmock.NewRows([]string{"default_sku", "spec_images", "media"}).AddRow(`"SKU_B"`,
			`[{"attributeId":"color","valueId":"blue","imageURL":"/blue.jpg"}]`,
			`{"/red.jpg":{"width":1500,"height":1200,"variants":{"1280":"/red-1280.jpg"}},"/blue.jpg":{"width":1400,"height":1000},"/long.jpg":{"width":1200,"height":2400}}`))
	mock.ExpectQuery(q.HGCommerceSKUOptionsSQL).WithArgs("CPRD_TEST", uint64(4)).
		WillReturnRows(sqlmock.NewRows([]string{"sku", "label", "pairs", "price", "group_price", "image", "available", "disabled"}).
			AddRow("SKU_A", `{"颜色":"红色"}`, `[{"attributeId":"color","valueId":"red"}]`, 100, nil, "/red.jpg", true, false).
			AddRow("SKU_B", `{"颜色":"蓝色"}`, `[{"attributeId":"color","valueId":"blue"}]`, 200, nil, "", true, false))
	mock.ExpectCommit()
	result, err := s.HGPublicSKUOptions(context.Background(), "buyer", "CPRD_TEST")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.SKUs) != 2 || result.SKUs[0].ImageURL != "/red.jpg" || result.SKUs[1].ImageURL != "/blue.jpg" || result.DefaultSKUID != "SKU_B" {
		t.Fatalf("稳定 SKU、规格图片继承与默认款不匹配：%+v", result)
	}
	if len(result.ImageMedia) != 2 || result.ImageMedia["/red.jpg"].Variants[1280] != "/red-1280.jpg" {
		t.Fatalf("SKU 只返回矩阵实际引用图片的衍生信息：%+v", result.ImageMedia)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
