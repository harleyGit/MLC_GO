package media

import (
	HGHandlerRegistry "MLC_GO/internal/handler"
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
	HGRouter "MLC_GO/internal/pkg/hg_router"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Permission "MLC_GO/internal/pkg/permission"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const hgInventoryAvatarNameFixture = "hg_user_20260101120000012345678_000001_0123456789abcdef.webp"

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
		{"", ":99:123"},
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
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryAvatarFirstSQL)).
		WithArgs("", 2).WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}).AddRow(uint64(8), nil))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? ORDER BY id DESC LIMIT ?")).
		WithArgs("image", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "mime_type", "byte_size", "state"}).AddRow("0123456789ABCDEF0123456789ABCDEF", "image", "image/png", uint64(100), "ready"))
	page, err := service.HGInventory(context.Background(), "image", "", 2)
	if err != nil || len(page.Items) != 2 || page.Items[0].Source != "legacy_mall" || page.Items[1].Source != "legacy_avatar" || page.NextCursor != "image:3:8" {
		t.Fatalf("跨来源分页或类型过滤不正确: %+v, %v", page, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryAvatarSQL)).
		WithArgs("", uint64(8), 3).WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? ORDER BY id DESC LIMIT ?")).
		WithArgs("image", 3).WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "mime_type", "byte_size", "state"}).AddRow("0123456789ABCDEF0123456789ABCDEF", "image", "image/png", uint64(100), "ready"))
	next, err := service.HGInventory(context.Background(), "image", page.NextCursor, 2)
	if err != nil || len(next.Items) != 1 || next.NextCursor != "" || next.Items[0].Status != "legacy:ready" ||
		next.Items[0].Purpose != "legacy_im" || next.Items[0].Scene != "chat_image" {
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
	page, err := service.hgInventoryForActor(context.Background(), "current-actor", hgInventoryFilter{kind: "audio"}, "", 1)
	if err != nil || len(page.Items) != 1 || !page.Items[0].OwnedByMe || page.Items[0].UndoUntil != 1796200000000 || page.NextCursor == "" {
		t.Fatalf("未标记当前操作者自己的资源: %+v, %v", page, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventoryPurposeAvatarBeforePagination(t *testing.T) {
	db, mock := hgMockDB(t)
	service := &HGService{db: db}
	filter := hgInventoryFilter{kind: "image", purpose: "user_avatar"}
	columns := []string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryPurposeKindFirstSQL)).WithArgs("actor", "user_avatar", "image", 3).
		WillReturnRows(sqlmock.NewRows(columns).AddRow(hgAdminActionAsset, "user_avatar", "image/webp", 123, "ready", true, nil))
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryAvatarFirstSQL)).WithArgs("actor", 2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}).
			AddRow(uint64(19), "http://localhost:8080/uploads/user/"+hgInventoryAvatarNameFixture).AddRow(uint64(7), nil))

	page, err := service.hgInventoryForActor(context.Background(), "actor", filter, "", 2)
	if err != nil || len(page.Items) != 2 || page.NextCursor != "image:user_avatar:3:19" {
		t.Fatalf("头像盘点或游标错误: %+v，%v", page, err)
	}
	hgOwnAvatar := page.Items[1]
	if page.Items[0].Scene != "user_avatar" || hgOwnAvatar.Source != "legacy_avatar" ||
		hgOwnAvatar.Purpose != "legacy_avatar" || hgOwnAvatar.Scene != "user_avatar" || hgOwnAvatar.Status != "legacy:unverified" ||
		!hgOwnAvatar.OwnedByMe || hgOwnAvatar.FileName != hgInventoryAvatarNameFixture {
		t.Fatalf("本人头像未保留旧来源、标记本人和文件名: %+v", page.Items)
	}
	for _, changed := range []hgInventoryFilter{{kind: "image", purpose: "product_main"}, {purpose: "user_avatar"}, {kind: "image"}} {
		if _, err = service.hgInventoryForActor(context.Background(), "actor", changed, page.NextCursor, 2); !errors.Is(err, HGErrInvalid) {
			t.Fatalf("复用其他场景/种类的游标: %+v，%v", changed, err)
		}
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryAvatarSQL)).WithArgs("actor", uint64(19), 3).
		WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}).AddRow(uint64(7), nil))
	next, err := service.hgInventoryForActor(context.Background(), "actor", filter, page.NextCursor, 2)
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != "7" || next.NextCursor != "" {
		t.Fatalf("头像续页错误: %+v，%v", next, err)
	}
	if next.Items[0].OwnedByMe || next.Items[0].FileName != "" {
		t.Fatal("续页误返回其他用户头像的本人标记或文件名")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventoryPurposeSeparateCommerceAndCategorySources(t *testing.T) {
	db, mock := hgMockDB(t)
	service := &HGService{db: db}
	columns := []string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryPurposeFirstSQL)).WithArgs("actor", "product_main", 3).
		WillReturnRows(sqlmock.NewRows(columns))
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryMallFirstSQL)).WithArgs(3).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(9), 2))
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryCommerceFirstSQL)).WithArgs(2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(9), 1).AddRow(uint64(2), 2))
	filter := hgInventoryFilter{purpose: "product_main"}
	page, err := service.hgInventoryForActor(context.Background(), "actor", filter, "", 2)
	if err != nil || len(page.Items) != 2 || page.Items[0].Source != "legacy_mall" || page.Items[1].Source != "legacy_commerce" ||
		page.Items[0].Scene != "product_main" || page.Items[1].Scene != "product_main" || page.NextCursor != ":product_main:5:9" {
		t.Fatalf("商品主图未按来源与场景收敛: %+v，%v", page, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryCommerceSQL)).WithArgs(uint64(9), 3).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(2), 2))
	next, err := service.hgInventoryForActor(context.Background(), "actor", filter, page.NextCursor, 2)
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != "2" || next.NextCursor != "" {
		t.Fatalf("人民币商品图续页失败: %+v，%v", next, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryPurposeKindFirstSQL)).WithArgs("actor", "category_image", "image", 3).
		WillReturnRows(sqlmock.NewRows(columns))
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryCategoryFirstSQL)).WithArgs(3).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(6), 2))
	categories, err := service.hgInventoryForActor(context.Background(), "actor", hgInventoryFilter{kind: "image", purpose: "category_image"}, "", 2)
	if err != nil || len(categories.Items) != 1 || categories.Items[0].Source != "legacy_commerce_category" ||
		categories.Items[0].Scene != "category_image" || categories.Items[0].Kind != "image" {
		t.Fatalf("类目图混入商品主图，或无法独立盘点: %+v，%v", categories, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGInventoryPurposeHTTPValidation(t *testing.T) {
	db, mock := hgMockDB(t)
	handler := HGNewHandler(&HGService{db: db})
	request := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, hgBasePath+"/admin/assets/list?"+query, nil)
		ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "actor-fixture"})
		w := httptest.NewRecorder()
		handler.HGInventoryList(w, req.WithContext(ctx))
		return w
	}
	for _, query := range []string{
		"kind=image&purpose=USER_AVATAR", "purpose=user_avatar&purpose=product_main",
		"purpose=user_avatar&cursor=image%3A3%3A20&kind=image", "purpose=bad%ZZ", "purpose=user_avatar&limit=51",
	} {
		if w := request(query); w.Code != http.StatusBadRequest {
			t.Errorf("%s 未按参数错误处理: %d", query, w.Code)
		}
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryPurposeKindFirstSQL)).WithArgs("actor-fixture", "user_avatar", "video", 21).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}))
	w := request("kind=video&purpose=user_avatar&cursor=&limit=20")
	var response struct {
		Result HGInventoryPage `json:"result"` // 未协商业务媒体类型时旧协议的成功负载。
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil ||
		w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		response.Result.Items == nil || len(response.Result.Items) != 0 {
		t.Fatalf("合法但无匹配的交集未返回空页: %d %s", w.Code, w.Body)
	}
	for _, hgCase := range []struct {
		ref  string // 本人当前头像的合成存储引用。
		name string // 回包中允许展示的文件名；外链或查询串省略。
	}{
		{"/uploads/user/hg_user_20260101120000_001.png", "hg_user_20260101120000_001.png"},
		{"https://example.invalid/uploads/user/" + hgInventoryAvatarNameFixture, ""},
		{"http://localhost:8080/uploads/user/" + hgInventoryAvatarNameFixture + "?version=fixture", ""},
	} {
		mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryPurposeFirstSQL)).WithArgs("actor-fixture", "user_avatar", 21).
			WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}))
		mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryAvatarFirstSQL)).WithArgs("actor-fixture", 21).
			WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}).AddRow(uint64(12), hgCase.ref).AddRow(uint64(9), nil))
		w = request("kind=&purpose=user_avatar&cursor=&limit=20")
		response.Result = HGInventoryPage{} // 省略字段不能沿用前一响应的解码值。
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK ||
			w.Header().Get("Cache-Control") != "no-store" || len(response.Result.Items) != 2 ||
			!response.Result.AvatarPreviewOn || response.Result.PreviewOn ||
			!response.Result.Items[0].OwnedByMe || response.Result.Items[0].FileName != hgCase.name ||
			response.Result.Items[1].OwnedByMe || response.Result.Items[1].FileName != "" ||
			strings.Contains(w.Body.String(), hgCase.ref) {
			t.Fatalf("头像场景回包未只为本人提供安全的文件名: %d %s", w.Code, w.Body)
		}
	}
	for _, sql := range []string{
		SQL.HGMediaInventoryNewKindFirstSQL, SQL.HGMediaInventoryMallFirstSQL,
		SQL.HGMediaInventoryAvatarFirstSQL, SQL.HGMediaInventoryIMKindFirstSQL,
	} {
		expect := mock.ExpectQuery(regexp.QuoteMeta(sql))
		switch sql {
		case SQL.HGMediaInventoryNewKindFirstSQL:
			expect.WithArgs("actor-fixture", "image", 2).WillReturnRows(sqlmock.NewRows([]string{"asset_id", "purpose", "mime_type", "file_size", "status", "owned", "undo_until_ms"}))
		case SQL.HGMediaInventoryAvatarFirstSQL:
			expect.WithArgs("actor-fixture", 2).WillReturnRows(sqlmock.NewRows([]string{"id", "owned_avatar_url"}))
		case SQL.HGMediaInventoryIMKindFirstSQL:
			expect.WithArgs("image", 2).WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "mime_type", "file_size", "state"}))
		default:
			expect.WithArgs(2).WillReturnRows(sqlmock.NewRows([]string{"id", "status"}))
		}
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaInventoryCommerceFirstSQL)).WithArgs(2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(uint64(6), 2).AddRow(uint64(5), 1))
	w = request("kind=image&purpose=&cursor=&limit=1")
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK ||
		len(response.Result.Items) != 1 || response.Result.Items[0].Source != "legacy_commerce" ||
		response.Result.NextCursor != "image::5:6" {
		t.Fatalf("空场景应按种类筛选并包含新增来源: %d %s", w.Code, w.Body)
	}
	w = request("kind=image&cursor=image%3A%3A5%3A6&limit=1")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("旧请求不能复用新版盘点来源的游标: %d %s", w.Code, w.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
