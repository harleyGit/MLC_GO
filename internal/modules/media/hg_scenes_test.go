package media

import (
	HGRouter "MLC_GO/internal/pkg/hg_router"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Permission "MLC_GO/internal/pkg/permission"
	Utils "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGSceneRoutesProtectedWithoutStorage(t *testing.T) {
	catalog := HGInventoryRouteCatalog()
	root := http.NewServeMux()
	root.Handle(hgBasePath+"/", http.StripPrefix(hgBasePath, (&HGInventoryModule{handler: HGNewHandler(nil)}).Handler()))
	for _, path := range []string{"/scenes", "/admin/scenes/list", "/admin/scenes/detail", "/admin/scenes/create", "/admin/scenes/update", "/admin/scenes/delete"} {
		method := http.MethodGet
		var permissions []Permission.HGPermission
		if strings.HasPrefix(path, "/admin/") {
			permissions = []Permission.HGPermission{Permission.HGMediaSceneRead}
		}
		if path != "/scenes" && !strings.HasSuffix(path, "/list") && !strings.HasSuffix(path, "/detail") {
			method = http.MethodPost
			permissions = append(permissions, Permission.HGMediaSceneWrite)
		}
		index := slices.IndexFunc(catalog, func(item HGRouter.RouteCatalogItem) bool { return item.Path == hgBasePath+path })
		if index < 0 || catalog[index].Method != method || !catalog[index].NeedAuth || !slices.Equal(catalog[index].Permissions, permissions) {
			t.Fatalf("场景目录或权限错误: %s", path)
		}
		rec := httptest.NewRecorder()
		root.ServeHTTP(rec, httptest.NewRequest(method, hgBasePath+path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("缺少请求头的请求必须由 Guard 拦截：%s = %d", path, rec.Code)
		}
	}
}

func TestHGSceneOptionsBoundedAndNoStorageInfo(t *testing.T) {
	db, mock := hgMockDB(t)
	service := &HGService{db: db}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaSceneModuleOptionsSQL)).WithArgs("user", "", 2).
		WillReturnRows(sqlmock.NewRows([]string{"purpose", "name", "module", "mimes", "max", "replaceable", "enabled"}).
			AddRow("custom_test", "活动", "user", `["image/png"]`, 1024, false, true).
			AddRow("user_avatar", "头像", "user", `["image/png"]`, 10485760, true, true))
	page, err := service.hgSceneOptions(context.Background(), "user", "", 1)
	if err != nil || len(page.Items) != 1 || page.Next != "custom_test" {
		t.Fatalf("场景分页结果错误：%+v %v", page, err)
	}
	raw, err := json.Marshal(page)
	if err != nil || strings.Contains(string(raw), `"bucket"`) || strings.Contains(string(raw), `"require_audit"`) {
		t.Fatalf("公开选项泄露内部配置：%s %v", raw, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGSceneUploadEnforcesManagedPolicyWithoutFallback(t *testing.T) {
	for _, tc := range []struct {
		purpose string
		mimes   string
		want    error
	}{
		{"user_avatar", "", HGErrInvalid},              // 缺失、停用和删除都不能回退。
		{"user_avatar", `["image/png"]`, HGErrInvalid}, // MIME 编辑生效。
		{"custom_gallery", `["image/jpeg"]`, nil},      // 新分类无需改代码即可隔离上传。
		{"shop_logo", `["image/jpeg"]`, nil},
	} {
		t.Run(tc.purpose+tc.mimes, func(t *testing.T) {
			db, mock := hgMockDB(t)
			service := &HGService{db: db}
			req := hgTestRequest()
			req.Purpose = tc.purpose
			exp := mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaSceneUploadSQL)).WithArgs(tc.purpose)
			if tc.mimes == "" {
				exp.WillReturnError(sql.ErrNoRows)
			} else {
				exp.WillReturnRows(sqlmock.NewRows([]string{"mimes", "max"}).AddRow(tc.mimes, req.Size))
			}
			if err := service.hgValidateSceneUpload(context.Background(), req); !errors.Is(err, tc.want) {
				t.Fatalf("动态上传校验错误：%v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGSceneMutationValidationAndVersionAudit(t *testing.T) {
	db, mock := hgMockDB(t)
	service := &HGService{db: db}
	ctx := Utils.InjectTID(context.Background(), "scene-test")
	enabled := true
	values := hgSceneValues{Name: "测试海报", MIMEs: []string{"image/png"}, MaxSize: 2048, Enabled: &enabled}
	if err := service.hgSceneCreate(ctx, "admin", hgSceneCreate{hgSceneValues: values, Purpose: "chat_audio", Module: "chat"}); !errors.Is(err, HGErrInvalid) {
		t.Fatal("内置或保留场景不能被新增覆盖")
	}
	notAudited := values
	notAudited.MIMEs = []string{"text/html"}
	if err := hgSceneValidateValues("custom_test", notAudited); !errors.Is(err, HGErrInvalid) {
		t.Fatal("不能通过配置扩张审核白名单")
	}
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneCreateSQL)).
		WithArgs("custom_test", "system", "测试海报", "upload/custom_test", `["image/png"]`, 2048, true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
		WithArgs("admin", "media.scene.create", "media_scene", "custom_test", "scene-test", nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	if err := service.hgSceneCreate(ctx, "admin", hgSceneCreate{hgSceneValues: values, Purpose: "custom_test", Module: "system"}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneDeleteSQL)).WithArgs("custom_test", 1).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	if err := service.hgSceneDelete(ctx, "admin", hgSceneTarget{Purpose: "custom_test", Version: 1}); !errors.Is(err, HGErrConflict) {
		t.Fatalf("旧版本不得删除：%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
