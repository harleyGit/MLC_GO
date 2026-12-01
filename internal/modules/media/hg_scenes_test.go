package media

import (
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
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
	"unicode"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGSceneRoutesProtectedWithoutStorage(t *testing.T) {
	catalog := HGInventoryRouteCatalog()
	root := http.NewServeMux()
	root.Handle(hgBasePath+"/", http.StripPrefix(hgBasePath, (&HGInventoryModule{handler: HGNewHandler(nil)}).Handler()))
	for _, path := range []string{"/scenes", "/admin/scenes/list", "/admin/scenes/detail", "/admin/scenes/rules", "/admin/scenes/create", "/admin/scenes/update", "/admin/scenes/delete"} {
		method := http.MethodGet
		var permissions []Permission.HGPermission
		if strings.HasPrefix(path, "/admin/") {
			permissions = []Permission.HGPermission{Permission.HGMediaSceneRead}
		}
		if strings.HasSuffix(path, "/rules") {
			permissions = append(permissions, Permission.HGMediaSceneWrite)
		} else if path != "/scenes" && !strings.HasSuffix(path, "/list") && !strings.HasSuffix(path, "/detail") {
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

func TestHGSceneStickerCreateExplainsMIMEAndSize(t *testing.T) {
	for _, tc := range []struct {
		name    string // 测试的输入修正阶段。
		mimes   string // JSON MIME 数组。
		max     string // JSON 字节数。
		want    int    // 预期 HTTP 状态。
		message string // 客户端可见的具体原因，空表示只检查成功。
	}{
		{"非法 PDF", `["image/pdf","image/png","image/webp"]`, "20971520", http.StatusBadRequest, "application/pdf"},
		{"图片超限", `["image/png","image/webp"]`, "20971520", http.StatusBadRequest, "10 MiB"},
		{"合法表情包", `["image/png","image/webp"]`, "10485760", http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			if tc.want == http.StatusOK {
				mock.ExpectBegin()
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneCreateSQL)).
					WithArgs("custom_chat_sticker", "chat", "表情包", "upload/custom_chat_sticker", tc.mimes, 10485760, true).
					WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
					WithArgs("admin", "media.scene.create", "media_scene", "custom_chat_sticker", "sticker-fixture", nil).
					WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			}
			body := `{"purpose":"custom_chat_sticker","label":"表情包","mimes":` + tc.mimes + `,"max":` + tc.max + `,"enabled":true,"module":"chat"}`
			req := httptest.NewRequest(http.MethodPost, hgBasePath+"/admin/scenes/create", strings.NewReader(body))
			ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "admin"})
			rec := httptest.NewRecorder()
			HGNewHandler(&HGService{db: db}).hgSceneCreate(rec, req.WithContext(Utils.InjectTID(ctx, "sticker-fixture")))
			if rec.Code != tc.want || tc.message != "" && !strings.Contains(rec.Body.String(), tc.message) {
				t.Fatalf("状态=%d，响应=%s", rec.Code, rec.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGSceneMIMERulesMatchValidation(t *testing.T) {
	rules, err := hgSceneMIMERules("user_avatar")
	if err != nil || len(rules) != 3 || !slices.Contains(rules, hgSceneMIMERule{MIME: "image/png", Label: "PNG 图片", Max: 10 << 20}) ||
		slices.ContainsFunc(rules, func(rule hgSceneMIMERule) bool { return rule.MIME == "application/pdf" }) {
		t.Fatalf("内置场景规则不正确：%+v %v", rules, err)
	}
	rules, err = hgSceneMIMERules("")
	if err != nil || !slices.Contains(rules, hgSceneMIMERule{MIME: "application/pdf", Label: "PDF 文档", Max: 128 << 20}) ||
		slices.ContainsFunc(rules, func(rule hgSceneMIMERule) bool { return rule.MIME == "image/pdf" }) {
		t.Fatalf("自定义场景规则不正确：%+v %v", rules, err)
	}
	enabled := true
	if err = hgSceneValidateValues("support_evidence", hgSceneValues{
		Name: "客服凭证", MIMEs: []string{"image/jpeg", "image/png", "image/webp", "video/mp4", "application/pdf"},
		MaxSize: 20 << 20, Enabled: &enabled,
	}); err != nil {
		t.Fatalf("客服凭证种子配置必须能原样通过编辑校验：%v", err)
	}
	rules, err = hgSceneMIMERules("support_evidence")
	if err != nil || !slices.Contains(rules, hgSceneMIMERule{MIME: "image/webp", Label: "WebP 图片", Max: 10 << 20}) {
		t.Fatalf("客服凭证编辑表单缺少 WebP 及其上限：%+v %v", rules, err)
	}
	job := hgReviewJob{
		asset: "019ac000-0000-7000-8000-000000000001", purpose: "support_evidence",
		key: "quarantine/019ac000000070008000000000000001", mime: "image/webp", size: 123, sha: strings.Repeat("a", 64),
	}
	if !hgValidReviewRequest(job) {
		t.Fatal("客服凭证的 WebP 上传必须可以进入审核")
	}
}

func TestHGSceneRulesHTTPReturnsCompleteMIMEOptions(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, hgBasePath+"/admin/scenes/rules", nil)
	ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "admin"})
	rec := httptest.NewRecorder()
	HGNewHandler(nil).hgSceneRules(rec, req.WithContext(ctx))

	var response struct {
		Code  int               `json:"code"`   // 现有客户端使用的成功码。
		Rules []hgSceneMIMERule `json:"result"` // 表单多选使用的全部 MIME、中文名和上限。
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK ||
		response.Code != 200 || len(response.Rules) != len(hgReviewerMIMELimits) {
		t.Fatalf("规则接口未返回全部支持类型：HTTP %d，响应=%s，解码错误=%v", rec.Code, rec.Body.String(), err)
	}
	for _, rule := range response.Rules {
		if want := hgReviewerMIMELimits[rule.MIME]; want <= 0 || want != rule.Max {
			t.Fatalf("下拉选项与上传白名单不一致：%+v，预期上限 %d", rule, want)
		}
		if !strings.ContainsFunc(rule.Label, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			t.Fatalf("MIME %s 缺少中文展示名：%q", rule.MIME, rule.Label)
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
		mime    string
		mimes   string
		want    error
	}{
		{"user_avatar", "image/jpeg", "", HGErrInvalid},              // 缺失、停用和删除都不能回退。
		{"user_avatar", "image/jpeg", `["image/png"]`, HGErrInvalid}, // MIME 编辑生效。
		{"custom_gallery", "image/jpeg", `["image/jpeg"]`, nil},      // 新分类无需改代码即可隔离上传。
		{"shop_logo", "image/jpeg", `["image/jpeg"]`, nil},
		{"support_evidence", "image/webp", `["image/webp"]`, nil},
	} {
		t.Run(tc.purpose+tc.mimes, func(t *testing.T) {
			db, mock := hgMockDB(t)
			service := &HGService{db: db}
			req := hgTestRequest()
			req.Purpose = tc.purpose
			req.MIME = tc.mime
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
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneUpdateSQL)).
		WithArgs("已修改的海报", `["image/webp"]`, 4096, false, "custom_test", 1).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
		WithArgs("admin", "media.scene.update", "media_scene", "custom_test", "scene-test", nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	disabled := false
	update := hgSceneUpdate{
		hgSceneTarget: hgSceneTarget{Purpose: "custom_test", Version: 1},
		hgSceneValues: hgSceneValues{Name: "已修改的海报", MIMEs: []string{"image/webp"}, MaxSize: 4096, Enabled: &disabled},
	}
	if err := service.hgSceneUpdate(ctx, "admin", update); err != nil {
		t.Fatalf("应允许使用回填版本更新场景：%v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneDeleteSQL)).WithArgs("custom_test", 1).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	if err := service.hgSceneDelete(ctx, "admin", hgSceneTarget{Purpose: "custom_test", Version: 1}); !errors.Is(err, HGErrConflict) {
		t.Fatalf("旧版本不得删除：%v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaSceneDeleteSQL)).WithArgs("custom_test", 2).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
		WithArgs("admin", "media.scene.delete", "media_scene", "custom_test", "scene-test", nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	if err := service.hgSceneDelete(ctx, "admin", hgSceneTarget{Purpose: "custom_test", Version: 2}); err != nil {
		t.Fatalf("应使用当前版本逻辑删除场景并写入审计：%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
