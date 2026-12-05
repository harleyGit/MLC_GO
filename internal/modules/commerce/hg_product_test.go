package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"
)

func hgTestDraft() HGDraftInput {
	return HGDraftInput{CategoryID: "DIG-0001", ProductType: "PHYSICAL", Title: "测试实物", ImageURLs: []string{"/commerce/one.jpg"}, SKUs: []HGSKUInput{{SKUCode: "BLACK", Specs: map[string]string{"颜色": "黑色"}, PriceCent: 100, InitialStock: 0}, {SKUCode: "WHITE", Specs: map[string]string{"颜色": "白色"}, PriceCent: 101, InitialStock: 1}}}
}

// TestHGAdminCategoriesRequiresReviewButNotMerchant 验证管理员可读平台类目，商家接口仍需要已批准商家身份。
func TestHGAdminCategoriesRequiresReviewButNotMerchant(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := HGNewService(HGNewRepository(db), nil)
	if _, err := service.HGAdminCategories(context.Background(), "admin"); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("无审核权限必须拒绝: %v", err)
	}
	service.reviewer = hgCommerceTestReviewer{}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceAdminCategorySQL)).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "parent_id", "depth", "image_url"}).AddRow("DIG-PARENT", "普通父类目", nil, 1, "").AddRow("DIG-0012", "普通叶子类目", "DIG-PARENT", 2, ""))
	items, err := service.HGAdminCategories(context.Background(), "admin")
	if err != nil || len(items) != 2 || items[0].ID != "DIG-PARENT" || items[1].ID != "DIG-0012" || items[1].ParentID != "DIG-PARENT" {
		t.Fatalf("管理员类目读取失败: %v %+v", err, items)
	}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceMerchantSQL)).WithArgs("admin").WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}))
	if _, err := service.HGCategories(context.Background(), "admin"); !errors.Is(err, ErrHGMerchantRequired) {
		t.Fatalf("未入驻管理员不应获商家身份: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGMerchantCategoriesStillExcludeParents(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceMerchantSQL)).WithArgs("merchant").WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}).AddRow("m1"))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategorySQL)).WithArgs("m1").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "parent_id", "depth", "image_url"}).AddRow("DIG-0012", "普通叶子类目", "DIG-PARENT", 2, ""))
	items, err := HGNewRepository(db).HGCategories(context.Background(), "merchant")
	if err != nil || len(items) != 1 || items[0].ID != "DIG-0012" {
		t.Fatalf("商家类目应只返回叶子: %+v %v", items, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryParentEditKeepsChildReferences(t *testing.T) {
	for _, tc := range []struct {
		name, id, parent string
		want             error
	}{
		{name: "仅修改名称图片", id: "DIG-0001"},
		{name: "拒绝修改父类目ID", id: "DIG-0002", want: ErrHGCategoryEditConflict},
		{name: "拒绝移动父类目", id: "DIG-0001", parent: "OTHER", want: ErrHGCategoryEditConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryEditLockSQL)).WithArgs("DIG-0001").WillReturnRows(sqlmock.NewRows([]string{"parent_id", "depth", "name", "regulated", "image_url"}).AddRow(nil, 1, "旧名称", false, ""))
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryAnyChildSQL)).WithArgs("DIG-0001").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			if tc.want == nil {
				mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryUpdateSQL)).WithArgs("DIG-0001", nil, uint8(1), "新名称", "", "DIG-0001").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(q.HGInsertIAMAudit)).WithArgs("admin", "mall.category.updated", "commerce_category", "DIG-0001", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			item, err := HGNewRepository(db).HGEditCategory(context.Background(), "admin", "DIG-0001", HGCategoryEditRequest{CategoryID: tc.id, ParentID: tc.parent, Name: "新名称"})
			if !errors.Is(err, tc.want) || (tc.want == nil && (err != nil || item.Name != "新名称")) {
				t.Fatalf("编辑父类目: %+v %v", item, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGMerchantCategoryDenialExplainsRequirement(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/commerce/merchant/categories", nil)
	hgError(w, r, ErrHGMerchantRequired)
	var body struct {
		Code int `json:"code"` // 权限失败统一使用 ForbiddenCode，不再冒充参数无效。
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "mall_merchant.status=1") || !strings.Contains(w.Body.String(), "mall:merchant:review") || body.Code != 300004 {
		t.Fatalf("商家身份拒绝响应未说明条件或管理员路径: %d %s", w.Code, w.Body.String())
	}
}

func TestHGCategoryCreateInvalidRequestExplainsFields(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/admin/categories", nil)
	w := httptest.NewRecorder()
	hgError(w, r, ErrHGInvalid)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "类目参数无效") || !strings.Contains(w.Body.String(), "categoryId") || !strings.Contains(w.Body.String(), "parentId") || !strings.Contains(w.Body.String(), "imageURL") {
		t.Fatalf("创建类目失败应指出请求字段: %d %s", w.Code, w.Body.String())
	}
}

func TestHGCategoryInvalidFieldErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{ErrHGCategoryIDInvalid, "类目 ID 无效"},
		{ErrHGCategoryNameInvalid, "类目名称无效"},
		{ErrHGCategoryParentInvalid, "上级类目无效"},
		{ErrHGCategoryImageInvalid, "类目图片无效"},
	} {
		w := httptest.NewRecorder()
		hgError(w, httptest.NewRequest(http.MethodPost, "/admin/categories", nil), tc.err)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("字段错误未定位: %d %s", w.Code, w.Body.String())
		}
	}
}

func TestHGCategoryIDConflictExplainsRetryContract(t *testing.T) {
	w := httptest.NewRecorder()
	hgError(w, httptest.NewRequest(http.MethodPost, "/admin/categories", nil), ErrHGCategoryIDConflict)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "类目 ID 已被占用") || !strings.Contains(w.Body.String(), "categoryId") {
		t.Fatalf("类目 ID 冲突应说明更换或原样重试: %d %s", w.Code, w.Body.String())
	}
}

// TestHGCategoryImageBindRequiresOwner 验证伪造图片 URL 时回滚类目写入，不可绑定别人的资产。
func TestHGCategoryImageBindRequiresOwner(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryInsertSQL)).WithArgs("CAT-0031", nil, uint8(1), "类目", false, "https://example.test/pic.jpg").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaBindSQL)).WithArgs("CAT-0031", "https://example.test/pic.jpg", "https://example.test/pic.jpg", "admin").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	_, err = HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGCreateCategory(context.Background(), "admin", HGCategoryRequest{CategoryID: "CAT-0031", Name: "类目", ImageURL: "https://example.test/pic.jpg"})
	if !errors.Is(err, ErrHGInvalid) {
		t.Fatalf("伪造图片 URL 应拒绝并回滚: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryImageBindSucceedsForUploader(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryInsertSQL)).WithArgs("CAT-0032", nil, uint8(1), "类目", false, "/category.jpg").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaBindSQL)).WithArgs("CAT-0032", "/category.jpg", "/category.jpg", "admin").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGInsertIAMAudit)).WithArgs("admin", "mall.category.created", "commerce_category", "CAT-0032", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	item, err := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGCreateCategory(context.Background(), "admin", HGCategoryRequest{CategoryID: "CAT-0032", Name: "类目", ImageURL: "/category.jpg"})
	if err != nil || item.ID != "CAT-0032" || item.ImageURL != "/category.jpg" {
		t.Fatalf("应原子绑定本人类目图片: %+v %v", item, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryStringIDAndParentArePersisted(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryParentSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"depth", "regulated"}).AddRow(1, false))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryInsertSQL)).WithArgs("DIG-0001", "DIG-PARENT", uint8(2), "数码影音", false, "").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryProductExistsSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryInheritPublishSQL)).WithArgs("DIG-PARENT", "DIG-0001").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta(q.HGInsertIAMAudit)).WithArgs("admin", "mall.category.created", "commerce_category", "DIG-0001", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	item, err := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGCreateCategory(context.Background(), "admin", HGCategoryRequest{CategoryID: "DIG-0001", ParentID: "DIG-PARENT", Name: "数码影音"})
	if err != nil || item.ID != "DIG-0001" || item.Depth != 2 {
		t.Fatalf("字符串类目 ID 或上级未正确保存: %+v %v", item, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryCreateReplayUsesBusinessIDIdempotently(t *testing.T) {
	for _, tc := range []struct {
		name       string
		storedName string
		status     uint8
		want       error
	}{
		{name: "相同正文重试返回首次结果", storedName: "数码影音", status: 1},
		{name: "同 ID 不同正文拒绝覆盖", storedName: "已存在类目", status: 1, want: ErrHGCategoryIDConflict},
		{name: "已停用的同 ID 不得重新创建", storedName: "数码影音", status: 0, want: ErrHGCategoryIDConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryInsertSQL)).WithArgs("DIG-0001", nil, uint8(1), "数码影音", false, "/category.png").WillReturnError(&mysql.MySQLError{Number: 1062, Message: "duplicate category id"})
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryReplaySQL)).WithArgs("DIG-0001").WillReturnRows(sqlmock.NewRows([]string{"parent_id", "depth", "name", "regulated", "image_url", "status"}).AddRow(nil, 1, tc.storedName, false, "/category.png", tc.status))
			if tc.want == nil {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			item, err := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGCreateCategory(context.Background(), "admin", HGCategoryRequest{CategoryID: "DIG-0001", Name: "数码影音", ImageURL: "/category.png"})
			if !errors.Is(err, tc.want) || (tc.want == nil && (err != nil || item.ID != "DIG-0001")) {
				t.Fatalf("类目创建重试结果=%+v err=%v，期望=%v", item, err, tc.want)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGCategoryDeleteProtectsRelationshipsAndSoftDeletes(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		hasChild, hasProduct bool
		missing              bool
		want                 error
	}{
		{name: "无关联类目可停用"},
		{name: "存在启用子类目时拒绝", hasChild: true, want: ErrHGCategoryDeleteConflict},
		{name: "存在关联商品时拒绝", hasProduct: true, want: ErrHGCategoryDeleteConflict},
		{name: "不存在或已停用返回未找到", missing: true, want: sql.ErrNoRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			locked := sqlmock.NewRows([]string{"id"})
			if !tc.missing {
				locked.AddRow("DIG-0001")
			}
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryDeleteLockSQL)).WithArgs("DIG-0001").WillReturnRows(locked)
			if !tc.missing {
				mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryChildExistsSQL)).WithArgs("DIG-0001").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.hasChild))
				mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryProductExistsSQL)).WithArgs("DIG-0001").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.hasProduct))
			}
			if tc.want == nil {
				mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryDisableSQL)).WithArgs("DIG-0001").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(q.HGInsertIAMAudit)).WithArgs("admin", "mall.category.disabled", "commerce_category", "DIG-0001", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			err = HGNewRepository(db).HGDeleteCategory(context.Background(), "admin", "DIG-0001")
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("停用类目结果=%v，期望=%v", err, tc.want)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGCategoryEditMovesIDParentProductsAndImageAtomically(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryEditLockSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"parent_id", "depth", "name", "regulated", "image_url"}).AddRow(nil, 1, "旧类目", false, "/old.png"))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryAnyChildSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryProductExistsSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryParentSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"depth", "regulated"}).AddRow(1, false))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryProductExistsSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryNavigationMismatchSQL)).WithArgs("DIG-OLD", "DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"mismatch"}).AddRow(false))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryUpdateSQL)).WithArgs("DIG-NEW", "DIG-PARENT", uint8(2), "新类目", "/new.png", "DIG-OLD").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaMoveSQL)).WithArgs("DIG-NEW", "DIG-OLD").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaUnbindSQL)).WithArgs("DIG-NEW", "/old.png").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaBindSQL)).WithArgs("DIG-NEW", "/new.png", "/new.png", "admin").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(q.HGInsertIAMAudit)).WithArgs("admin", "mall.category.updated", "commerce_category", "DIG-NEW", "", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	item, err := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGEditCategory(context.Background(), "admin", "DIG-OLD", HGCategoryEditRequest{CategoryID: "DIG-NEW", ParentID: "DIG-PARENT", Name: "新类目", ImageURL: "/new.png"})
	if err != nil || item.ID != "DIG-NEW" || item.ParentID != "DIG-PARENT" || item.Depth != 2 || item.ImageURL != "/new.png" {
		t.Fatalf("类目编辑未同步关联: %+v %v", item, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryEditRejectsParentIDChange(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryEditLockSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"parent_id", "depth", "name", "regulated", "image_url"}).AddRow(nil, 1, "父类目", false, ""))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryAnyChildSQL)).WithArgs("DIG-PARENT").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()
	_, err = HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGEditCategory(context.Background(), "admin", "DIG-PARENT", HGCategoryEditRequest{CategoryID: "DIG-NEW", Name: "父类目"})
	if !errors.Is(err, ErrHGCategoryEditConflict) {
		t.Fatalf("父类目修改 ID 必须拒绝: %v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryEditRejectsIDChangeWithProducts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryEditLockSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"parent_id", "depth", "name", "regulated", "image_url"}).AddRow(nil, 1, "数码", false, ""))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryAnyChildSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryProductExistsSQL)).WithArgs("DIG-OLD").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()
	_, err = HGNewService(HGNewRepository(db), hgCommerceTestReviewer{}).HGEditCategory(context.Background(), "admin", "DIG-OLD", HGCategoryEditRequest{CategoryID: "DIG-NEW", Name: "数码"})
	if !errors.Is(err, ErrHGCategoryIDEditConflict) {
		t.Fatalf("有关联商品时修改类目 ID 必须拒绝: %v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCategoryImageCannotDeleteOtherUploaderAsset(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceCategoryMediaClaimDeleteSQL)).WithArgs("/other.jpg", "/other.jpg", "admin").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryMediaKeySQL)).WithArgs("/other.jpg", "/other.jpg", "admin").WillReturnRows(sqlmock.NewRows([]string{"storage_key"}))
	if err = HGNewMediaStore(db, nil).HGDeleteUnusedCategoryImage(context.Background(), "admin", "/other.jpg"); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("不能清理他人或已绑定的图片: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGValidateDraftBoundaries(t *testing.T) {
	base := hgTestDraft()
	if err := hgValidateDraft(base, false); err != nil {
		t.Fatalf("有效人民币草稿被拒绝：%v", err)
	}
	cases := []struct {
		name string
		edit func(*HGDraftInput)
		want error
	}{
		{"旧商品币种不可混用", func(d *HGDraftInput) { d.ProductType = "COIN" }, ErrHGInvalid},
		{"零价禁止", func(d *HGDraftInput) { d.SKUs[0].PriceCent = 0 }, ErrHGInvalid},
		{"重复规格拒绝", func(d *HGDraftInput) { d.SKUs[1].Specs = map[string]string{"颜色": "黑色"} }, ErrHGConflict},
		{"遗漏规格组合拒绝", func(d *HGDraftInput) {
			d.SKUs[0].Specs = map[string]string{"颜色": "黑色", "尺码": "S"}
			d.SKUs[1].Specs = map[string]string{"颜色": "白色", "尺码": "M"}
		}, ErrHGInvalid},
		{"图片 URL 不重复", func(d *HGDraftInput) { d.ImageURLs = append(d.ImageURLs, d.ImageURLs[0]) }, ErrHGInvalid},
		{"编辑需乐观锁版本", func(d *HGDraftInput) {}, ErrHGInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := hgTestDraft()
			tc.edit(&d)
			editing := tc.name == "编辑需乐观锁版本"
			err := hgValidateDraft(d, editing)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("草稿校验=%v，期望=%v", err, tc.want)
			}
		})
	}
}

func TestHGReviewRechecksMerchantAndCategory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		owner    string
		approve  bool
		category bool
		want     error
	}{
		{"本人不可自审", "reviewer", true, false, ErrHGForbidden},
		{"已禁用类目不可审核通过", "merchant-user", true, false, ErrHGInvalid},
		{"审核通过推进公开版本", "merchant-user", true, true, nil},
		{"驳回不改变公开版本", "merchant-user", false, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceReviewLockSQL)).WithArgs("CPRD_1").WillReturnRows(sqlmock.NewRows([]string{"audit_status", "sale_status", "version", "draft_version", "published_version", "user_id", "category_id"}).AddRow("PENDING", "ON_SHELF", 3, 2, 1, tc.owner, "CAT-0005"))
			if tc.owner != "reviewer" {
				mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceVersionTemplateSQL)).WithArgs("CPRD_1", uint64(2)).
					WillReturnRows(sqlmock.NewRows([]string{"category_id", "product_type", "template_version"}).AddRow("", "PHYSICAL", 0))
			}
			if tc.approve && tc.owner != "reviewer" {
				rows := sqlmock.NewRows([]string{"id"})
				if tc.category {
					rows.AddRow("CAT-0005")
				}
				mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCategoryLeafSQL)).WithArgs("CAT-0005").WillReturnRows(rows)
			}
			if tc.want == nil {
				reason := ""
				status := "APPROVED"
				published := 2
				if !tc.approve {
					reason = "图片不清晰"
					status = "REJECTED"
					published = 1
				} else {
					mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceInventoryEnsureSQL)).WithArgs("CPRD_1", uint64(2)).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceReviewVersionSQL)).WithArgs("reviewer", reason, "CPRD_1", uint64(2)).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceProductStateSQL)).WithArgs(status, "ON_SHELF", uint64(2), published, "CPRD_1", uint64(3)).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			reviewReason := "图片不清晰"
			if tc.approve {
				reviewReason = ""
			}
			err = HGNewRepository(db).HGReview(context.Background(), "reviewer", "CPRD_1", tc.approve, reviewReason)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("审核结果=%v，期望=%v", err, tc.want)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGSubmitRejectsReviewedVersion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceOwnerLockSQL)).WithArgs("CPRD_1", "merchant-user").WillReturnRows(sqlmock.NewRows([]string{"merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version"}).AddRow("SHOP_1", "CAT-0005", "REJECTED", "OFF_SHELF", 3, 1, 0))
	mock.ExpectRollback()
	if err = HGNewRepository(db).HGSubmit(context.Background(), "merchant-user", "CPRD_1", 3); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("已驳回版本必须编辑后重审：%v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGSubmitReplaySameOwnerAndVersion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceOwnerLockSQL)).WithArgs("CPRD_1", "owner").WillReturnRows(sqlmock.NewRows([]string{"merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version"}).AddRow("SHOP_1", "CAT-0005", "PENDING", "OFF_SHELF", 4, 1, 0))
	mock.ExpectRollback()
	if err = HGNewRepository(db).HGSubmit(context.Background(), "owner", "CPRD_1", 3); err != nil {
		t.Fatalf("本人同版本提交重试应返回首次成功：%v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGPublicDetailOnlyReadsPublishedVersion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommercePublicOneSQL)).WithArgs("CPRD_1").WillReturnRows(sqlmock.NewRows([]string{"id", "product_id", "merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version"}).AddRow(1, "CPRD_1", "SHOP_1", "CAT-0005", "PENDING", "ON_SHELF", 4, 2, 1))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceVersionSQL)).WithArgs("CPRD_1", uint64(1)).WillReturnRows(sqlmock.NewRows([]string{"title", "subtitle", "description", "images_json", "reject_reason", "category_id", "product_type", "template_version", "attributes_json", "attribute_display_json", "custom_specs_json"}).AddRow("已审核标题", "", "公开介绍", `["/one.jpg"]`, "", "", "PHYSICAL", 0, nil, nil, nil))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceSKUsSQL)).WithArgs("CPRD_1", uint64(1)).WillReturnRows(sqlmock.NewRows([]string{"sku_id", "sku_code", "specs_json", "price_cent", "initial_stock", "spec_pairs_json", "group_price_cent", "image_url", "membership_plan_id", "membership_plan_version", "stock_initialized"}).AddRow("CSKU_1", "BLACK", `{}`, 100, 2, nil, nil, "", "", 0, true))
	p, err := HGNewRepository(db).HGDetail(context.Background(), "viewer", "CPRD_1", "public")
	if err != nil || p.Title != "已审核标题" || p.AuditStatus != "APPROVED" || p.DraftVersion != 1 || p.PublishedVersion != 1 {
		t.Fatalf("公开视图泄露草稿或读取失败：%+v %v", p, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGListOwnerScopeBindsUser(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceMyPageSQL)).WithArgs("owner", uint64(99)).WillReturnRows(sqlmock.NewRows([]string{"id", "product_id", "merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version", "title", "images_json", "price"}))
	page, err := HGNewRepository(db).HGList(context.Background(), "owner", 99, "mine", "")
	if err != nil || len(page.List) != 0 {
		t.Fatalf("本人列表查询失败：%+v %v", page, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestHGCategoryDrilldownAndPublicFiltering 检查管理员原有全量入口、买家只读入口及参数绑定。
func TestHGCategoryDrilldownAndPublicFiltering(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	cols := []string{"id", "name", "parent_id", "depth", "image_url"}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceChildCategorySQL)).WithArgs("DIG-ROOT").
		WillReturnRows(sqlmock.NewRows(cols).AddRow("DIG-CHILD", "手机", "DIG-ROOT", 2, ""))
	items, err := service.HGAdminCategories(context.Background(), "reviewer", "DIG-ROOT")
	if err != nil || len(items) != 1 || items[0].ParentID != "DIG-ROOT" {
		t.Fatalf("审核员下钻失败: %+v %v", items, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceRootCategorySQL)).
		WillReturnRows(sqlmock.NewRows(cols).AddRow("DIG-ROOT", "数码", nil, 1, ""))
	items, err = service.HGPublicCategories(context.Background(), "buyer", "")
	if err != nil || len(items) != 1 || items[0].ID != "DIG-ROOT" {
		t.Fatalf("买家根节点失败: %+v %v", items, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceChildCategorySQL)).WithArgs("DIG-ROOT").
		WillReturnRows(sqlmock.NewRows(cols).AddRow("DIG-CHILD", "手机", "DIG-ROOT", 2, ""))
	items, err = service.HGPublicCategories(context.Background(), "buyer", "DIG-ROOT")
	if err != nil || len(items) != 1 || items[0].Depth != 2 {
		t.Fatalf("买家直属子节点失败: %+v %v", items, err)
	}
	if _, err = service.HGPublicCategories(context.Background(), "", ""); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("未登录读取类目必须拒绝: %v", err)
	}
	for _, invalid := range []string{"../../other", strings.Repeat("a", 65)} {
		if _, err = service.HGPublicCategories(context.Background(), "buyer", invalid); !errors.Is(err, ErrHGCategoryIDInvalid) {
			t.Fatalf("非法 parentId 应拒绝: %v", err)
		}
		if _, err = service.HGList(context.Background(), "buyer", "", "public", invalid); !errors.Is(err, ErrHGCategoryIDInvalid) {
			t.Fatalf("非法 categoryId 应拒绝: %v", err)
		}
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestHGPublicCoinCategoryRequiresEnabledParent 虚拟入口仅返回导航标识，不读取或混合 M币商品。
func TestHGPublicCoinCategoryRequiresEnabledParent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		depth uint8
		found bool
		want  uint8
	}{
		{name: "一级父类目", depth: 1, found: true, want: 2},
		{name: "二级父类目", depth: 2, found: true, want: 3},
		{name: "三级不能继续下钻", depth: 3, found: true},
		{name: "未启用或不存在的父类目", found: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			parent := mock.ExpectQuery(regexp.QuoteMeta(q.HGCommercePublicVirtualParentSQL)).WithArgs(hgMallCoinParentCategoryID)
			if tc.found {
				parent.WillReturnRows(sqlmock.NewRows([]string{"depth"}).AddRow(tc.depth))
				mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceChildCategorySQL)).WithArgs(hgMallCoinParentCategoryID).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "parent_id", "depth", "image_url"}).
						AddRow("CNY-CHILD", "人民币子类目", hgMallCoinParentCategoryID, tc.depth+1, ""))
			} else {
				parent.WillReturnError(sql.ErrNoRows)
			}
			items, err := HGNewService(HGNewRepository(db), nil).HGPublicCategories(context.Background(), "buyer", hgMallCoinParentCategoryID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == 0 {
				if tc.found && (len(items) != 1 || items[0].CatalogType != "") {
					t.Fatalf("层级已满不得追加虚拟入口: %+v", items)
				}
				if !tc.found && len(items) != 0 {
					t.Fatalf("无父节点不得返回类目: %+v", items)
				}
			} else if len(items) != 2 || items[0].ID != "CNY-CHILD" ||
				items[1].ID != hgMallCoinCategoryID || items[1].ParentID != hgMallCoinParentCategoryID ||
				items[1].Depth != tc.want || items[1].CatalogType != "MLC_COIN" {
				t.Fatalf("未正确标记独立 M币目录: %+v", items)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestHGPublicCoinCategoryCollision 拒绝真实类目占用虚拟 ID，避免客户端将 CNY 商品误判为 M币。
func TestHGPublicCoinCategoryCollision(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommercePublicVirtualParentSQL)).WithArgs(hgMallCoinParentCategoryID).
		WillReturnRows(sqlmock.NewRows([]string{"depth"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceChildCategorySQL)).WithArgs(hgMallCoinParentCategoryID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "parent_id", "depth", "image_url"}).
			AddRow(hgMallCoinCategoryID, "真实类目", hgMallCoinParentCategoryID, 2, ""))
	if _, err := HGNewRepository(db).HGPublicCategories(context.Background(), hgMallCoinParentCategoryID); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("真实类目 ID 冲突必须拒绝: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestHGPublicPageCategoryBindsCursor 确认类目与游标进入同一个有界查询；无类目保持原路径。
func TestHGPublicPageCategoryBindsCursor(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cols := []string{"id", "product_id", "merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version", "title", "images_json", "price"}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommercePublicCategoryPageSQL)).WithArgs("DIG-ROOT", uint64(99)).WillReturnRows(sqlmock.NewRows(cols))
	page, err := HGNewService(HGNewRepository(db), nil).HGList(context.Background(), "buyer", "99", "public", "DIG-ROOT")
	if err != nil || len(page.List) != 0 {
		t.Fatalf("类目筛选查询失败: %+v %v", page, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommercePublicPageSQL)).WithArgs(uint64(99)).WillReturnRows(sqlmock.NewRows(cols))
	_, err = HGNewService(HGNewRepository(db), nil).HGList(context.Background(), "buyer", "99", "public")
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGCreateDraftRejectsReusedKeyWithDifferentBody(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	draft := hgTestDraft()
	other := hgTestDraft()
	other.Title = "原始内容"
	old, _ := json.Marshal(other)
	oldHash := sha256.Sum256(old)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceMerchantLockSQL)).WithArgs("merchant-user").WillReturnRows(sqlmock.NewRows([]string{"merchant_id"}).AddRow("SHOP_1"))
	mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceCreateReplaySQL)).WithArgs("SHOP_1", "stable-key").WillReturnRows(sqlmock.NewRows([]string{"request_hash", "product_id"}).AddRow(oldHash[:], "CPRD_1"))
	mock.ExpectRollback()
	_, err = HGNewRepository(db).HGCreateDraft(context.Background(), "merchant-user", "stable-key", draft)
	if !errors.Is(err, ErrHGConflict) {
		t.Fatalf("同幂等键异正文应拒绝：%v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGArchivePreservesHistoryAndRejectsPending(t *testing.T) {
	for _, tc := range []struct {
		name, audit string
		want        error
	}{
		{"待审不得归档", "PENDING", ErrHGConflict},
		{"已上架归档", "APPROVED", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(q.HGCommerceOwnerLockSQL)).WithArgs("CPRD_1", "owner").WillReturnRows(sqlmock.NewRows([]string{"merchant_id", "category_id", "audit_status", "sale_status", "version", "draft_version", "published_version"}).AddRow("SHOP_1", "CAT-0005", tc.audit, "ON_SHELF", 2, 1, 1))
			if tc.want == nil {
				mock.ExpectExec(regexp.QuoteMeta(q.HGCommerceProductStateSQL)).WithArgs("APPROVED", "DELETED", uint64(1), uint64(1), "CPRD_1", uint64(2)).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			err = HGNewRepository(db).HGArchive(context.Background(), "owner", "CPRD_1", 2)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("归档结果=%v，期望=%v", err, tc.want)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
