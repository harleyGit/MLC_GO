package media

import (
	HGHandlerRegistry "MLC_GO/internal/handler"
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
	HGRouter "MLC_GO/internal/pkg/hg_router"
	Permission "MLC_GO/internal/pkg/permission"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGInventoryRegistersWithoutObjectStore(t *testing.T) {
	t.Setenv("MLC_MEDIA_S3_ENDPOINT", "")
	HGHandlerRegistry.ClearModules()
	t.Cleanup(HGHandlerRegistry.ClearModules)
	db, mock := hgMockDB(t)
	runtime, err := HGRegister(db)
	if err != nil || runtime != nil {
		t.Fatalf("未启用存储时不应启动上传服务: %v, %v", runtime, err)
	}
	modules := HGHandlerRegistry.GetRegisteredModules()
	if len(modules) != 1 || modules[0].BasePath() != hgBasePath {
		t.Fatalf("未注册不依赖对象存储的媒体模块: %v", modules)
	}
	catalog := HGInventoryRouteCatalog()
	if len(catalog) == 0 || catalog[0].Path != hgBasePath+"/admin/assets/list" || len(catalog[0].Permissions) != 1 || catalog[0].Permissions[0] != Permission.HGMediaInventoryRead {
		t.Fatalf("盘点与场景路由目录和 IAM 权限未保持一致: %v", catalog)
	}
	root := HGHandlerRegistry.NewBusinessRootHandler(catalog)
	for _, tc := range []struct {
		method string // 请求使用的 HTTP 方法。
		path   string // 相对媒体模块前缀的路径。
		want   int    // 未提供客户端头和令牌时的 HTTP 状态。
	}{
		{http.MethodGet, "/admin/assets/list", http.StatusBadRequest},
		{http.MethodGet, "/scenes", http.StatusBadRequest},
		{http.MethodGet, "/admin/scenes/list", http.StatusBadRequest},
		{http.MethodPost, "/uploads/init", http.StatusBadRequest},
		{http.MethodPost, "/uploads/complete", http.StatusBadRequest},
		{http.MethodGet, "/uploads/init", http.StatusMethodNotAllowed},
		{http.MethodGet, "/assets/status", http.StatusNotFound},
		{http.MethodGet, "/assets/download", http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, hgBasePath+tc.path, nil)
		w := httptest.NewRecorder()
		root.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s %s: 状态 %d，期望 %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestHGUploadRoutesUnavailableWithoutObjectStore 验证上传目录、绑定以及两种响应协议。
func TestHGUploadRoutesUnavailableWithoutObjectStore(t *testing.T) {
	catalog := HGInventoryRouteCatalog()
	mux := http.NewServeMux()
	HGRouter.BindRouteSpecs(mux, hgInventoryOnlyRoutes(HGNewHandler(nil)))
	for _, path := range []string{"/uploads/init", "/uploads/complete"} {
		var found bool
		for _, route := range catalog {
			if route.Path == hgBasePath+path && route.Method == http.MethodPost && route.NeedAuth {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s 未出现在需要登录的上传目录", path)
		}
		for _, tc := range []struct {
			accept  string                 // 空值使用旧协议，指定业务媒体类型时使用新版。
			code    HGResponse.HGErrorCode // 对应响应协议的服务不可用码。
			message string                 // 对应响应协议的公开文案。
		}{
			{"", HGResponse.ServiceUnavailableCode, "当前环境未启用媒体隔离上传"},
			{HGResponse.HGBusinessMediaType, HGResponse.HGErrorCode(hgerrors.HGCommonUnavailable), hgerrors.HGCommonUnavailable.Definition().Message},
		} {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Set("Accept", tc.accept)
			// 绑定层依赖 JWT 中间件注入的身份；根入口的 Guard 由上面的用例独立验证。
			ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "owner-fixture"})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req.WithContext(ctx))
			var response struct {
				Code    HGResponse.HGErrorCode `json:"code"`    // 客户端可见的错误码。
				Message string                 `json:"message"` // 客户端可见的错误文案。
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusServiceUnavailable ||
				response.Code != tc.code || response.Message != tc.message {
				t.Errorf("%s (%s): HTTP %d，响应 %s，解码错误 %v", path, tc.accept, w.Code, w.Body, err)
			}
		}
	}
}

func TestHGInventoryRouteHasIndependentReadPermission(t *testing.T) {
	for _, route := range HGRouteCatalog() {
		if route.Path != "/api/v1/media/admin/assets/list" {
			continue
		}
		if route.Method != http.MethodGet || !route.NeedAuth || len(route.Permissions) != 1 || route.Permissions[0] != Permission.HGMediaInventoryRead {
			t.Fatalf("盘点路由未限制活动管理员和专用权限: %+v", route)
		}
		return
	}
	t.Fatal("媒体盘点路由未出现在 API Guard 同源目录")
}

func TestHGInventoryCursorRejectsInvalidAndCrossKind(t *testing.T) {
	db, mock := hgMockDB(t)
	service, _ := HGNewService(db, &hgFakeStore{}, "mlc-temp")
	for _, tc := range []struct{ kind, cursor string }{
		{"invalid", ""},
		{"image", "video:1:123"},
		{"", ":5:123"},
		{"image", "image:2:123"},
		{"", ":4:bad-hex"},
		{"", ":1:1 OR 1=1"},
		{"", ":0:invalid-id"},
	} {
		if _, err := service.HGInventory(context.Background(), tc.kind, tc.cursor, 20); !errors.Is(err, HGErrInvalid) {
			t.Fatalf("非法游标仍访问 SQL: %+v, %v", tc, err)
		}
	}
	if _, err := service.HGInventory(context.Background(), "", "", 51); !errors.Is(err, HGErrInvalid) {
		t.Fatal("超过页上限仍放行")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventorySourceCursorAndCategory(t *testing.T) {
	db, mock := hgMockDB(t)
	service, _ := HGNewService(db, &hgFakeStore{}, "mlc-temp")
	mock.ExpectQuery("FROM media_assets WHERE media_kind=").WithArgs("", "image", 3).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id,status FROM mall_product_image ORDER BY id DESC LIMIT ?")).
		WithArgs(3).WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(9), 1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM users WHERE hg_has_avatar=1 ORDER BY id DESC LIMIT ?")).
		WithArgs(2).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uint64(8)))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? ORDER BY id DESC LIMIT ?")).
		WithArgs("image", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "mime_type", "byte_size", "state"}).AddRow("0123456789ABCDEF0123456789ABCDEF", "image", "image/png", uint64(100), "ready"))
	page, err := service.HGInventory(context.Background(), "image", "", 2)
	if err != nil || len(page.Items) != 2 || page.Items[0].Source != "legacy_mall" || page.Items[1].Source != "legacy_avatar" || page.NextCursor != "image:3:8" {
		t.Fatalf("跨来源分页或类型过滤不正确: %+v, %v", page, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM users WHERE hg_has_avatar=1 AND id<? ORDER BY id DESC LIMIT ?")).
		WithArgs(uint64(8), 3).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? ORDER BY id DESC LIMIT ?")).
		WithArgs("image", 3).WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "mime_type", "byte_size", "state"}).AddRow("0123456789ABCDEF0123456789ABCDEF", "image", "image/png", uint64(100), "ready"))
	next, err := service.HGInventory(context.Background(), "image", page.NextCursor, 2)
	if err != nil || len(next.Items) != 1 || next.NextCursor != "" || next.Items[0].Status != "legacy:ready" || next.Items[0].Purpose != "legacy_im" {
		t.Fatalf("旧 IM 私有附件元数据游标错误: %+v, %v", next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventoryStopsOnMissingLegacySource(t *testing.T) {
	db, mock := hgMockDB(t)
	service, _ := HGNewService(db, &hgFakeStore{}, "mlc-temp")
	mock.ExpectQuery("FROM media_assets ORDER BY asset_id DESC LIMIT").WithArgs("", 2).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}))
	mock.ExpectQuery("FROM mall_product_image ORDER BY id DESC LIMIT").WithArgs(2).WillReturnError(errors.New("缺少旧来源表"))
	page, err := service.HGInventory(context.Background(), "", "", 1)
	if err == nil || len(page.Items) != 0 {
		t.Fatalf("旧来源失败仍返回局部结果: %+v, %v", page, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventoryOnlyMarksActorOwnedRows(t *testing.T) {
	db, mock := hgMockDB(t)
	service := &HGService{db: db}
	mock.ExpectQuery("FROM media_assets WHERE media_kind=").WithArgs("current-actor", "audio", 2).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}).
			AddRow(hgAdminActionAsset, "chat_audio", "audio/ogg", 100, "deleting", true, 1796200000000).
			AddRow("019ac000-0000-7000-8000-000000000002", "chat_audio", "audio/ogg", 100, "ready", false, nil))
	page, err := service.hgInventoryForActor(context.Background(), "current-actor", "audio", "", 1)
	if err != nil || len(page.Items) != 1 || !page.Items[0].OwnedByMe || page.Items[0].UndoUntil != 1796200000000 || page.NextCursor == "" {
		t.Fatalf("未标记当前操作者自己的资源: %+v, %v", page, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
