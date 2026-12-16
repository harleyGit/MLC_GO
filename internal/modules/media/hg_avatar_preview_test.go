package media

import (
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
	HGRouter "MLC_GO/internal/pkg/hg_router"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Permission "MLC_GO/internal/pkg/permission"
	HGUpload "MLC_GO/internal/pkg/upload"
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// hgAvatarPreviewAuthorizer 模拟全局权限判定；夹具中仅管理员主体可能通过授权。
type hgAvatarPreviewAuthorizer []Permission.HGPermission

func (hgGrants hgAvatarPreviewAuthorizer) HasAssetPermission(_ context.Context, hgActor, hgPermission string) (bool, error) {
	return hgActor == "avatar-admin-fixture" && slices.Contains(hgGrants, Permission.HGPermission(hgPermission)), nil
}

func TestHGAvatarPreviewRouteWithAndWithoutObjectStorage(t *testing.T) {
	const hgSubPath = "/admin/avatars/preview"
	for _, hgSpecs := range [][]HGRouter.RouteSpec{hgRoutes(HGNewHandler(nil)), hgInventoryOnlyRoutes(HGNewHandler(nil))} {
		hgCatalog := HGRouter.BuildRouteCatalogItems(hgSpecs)
		hgIndex := slices.IndexFunc(hgCatalog, func(hgRoute HGRouter.RouteCatalogItem) bool { return hgRoute.Path == hgBasePath+hgSubPath })
		if hgIndex < 0 || hgCatalog[hgIndex].Method != http.MethodGet || !hgCatalog[hgIndex].NeedAuth ||
			hgCatalog[hgIndex].PermissionMatch != HGRouter.HGPermissionMatchAll ||
			!slices.Equal(hgCatalog[hgIndex].Permissions, []Permission.HGPermission{Permission.HGMediaInventoryRead, Permission.HGMediaAssetPreview}) {
			t.Fatal("头像预览入口未注册为双权限只读路由")
		}
		hgRoot := http.NewServeMux()
		hgRoot.Handle(hgBasePath+"/", http.StripPrefix(hgBasePath, HGRouter.NewRouteGroup(HGRouter.RouteGroupConfig{}, hgSpecs)))
		hgResponse := httptest.NewRecorder()
		hgRoot.ServeHTTP(hgResponse, httptest.NewRequest(http.MethodGet, hgBasePath+hgSubPath+"?avatar_id=12", nil))
		if hgResponse.Code != http.StatusBadRequest {
			t.Fatalf("头像预览未经过 API Guard，HTTP %d", hgResponse.Code)
		}
	}
}

func TestHGAvatarPreviewReadsOnlyCurrentManagedFilesWithBothPermissions(t *testing.T) {
	const (
		hgName    = "hg_user_20260101120000_001.png"
		hgMissing = "hg_user_20260101120000_002.png"
		hgLink    = "hg_user_20260101120000_003.png"
		hgInvalid = "hg_user_20260101120000_004.png"
		hgLarge   = "hg_user_20260101120000_005.png"
		hgMonthly = "ua/202601/21/0.png" // 2026 年 Epoch 上的 ID 0 及其 CRC32 分片。
		hgShort   = "ua/b7/1.png"        // 无年月目录的 ID 1；不存在对应的历史对象。
	)
	t.Chdir(t.TempDir())
	hgDir := filepath.Join("uploads", "user") // 每个测试只访问隔离的合成头像目录。
	if hgErr := os.MkdirAll(hgDir, 0700); hgErr != nil {
		t.Fatal(hgErr)
	}
	var hgImage bytes.Buffer
	if hgErr := png.Encode(&hgImage, image.NewRGBA(image.Rect(0, 0, 1, 1))); hgErr != nil {
		t.Fatal(hgErr)
	}
	if hgErr := os.WriteFile(filepath.Join(hgDir, hgName), hgImage.Bytes(), 0600); hgErr != nil {
		t.Fatal(hgErr)
	}
	for _, hgKey := range []string{hgMonthly, hgShort} {
		hgPath := filepath.Join("uploads", hgKey)
		if hgErr := os.MkdirAll(filepath.Dir(hgPath), 0700); hgErr != nil {
			t.Fatal(hgErr)
		}
		if hgErr := os.WriteFile(hgPath, hgImage.Bytes(), 0600); hgErr != nil {
			t.Fatal(hgErr)
		}
	}
	if hgErr := os.Symlink(hgName, filepath.Join(hgDir, hgLink)); hgErr != nil {
		t.Fatal(hgErr)
	}
	if hgErr := os.WriteFile(filepath.Join(hgDir, hgInvalid), []byte("非图片的合成测试文件"), 0600); hgErr != nil {
		t.Fatal(hgErr)
	}
	hgLargePath := filepath.Join(hgDir, hgLarge)
	if hgErr := os.WriteFile(hgLargePath, hgImage.Bytes(), 0600); hgErr != nil {
		t.Fatal(hgErr)
	}
	if hgErr := os.Truncate(hgLargePath, HGUpload.DefaultMaxFileSize+1); hgErr != nil {
		t.Fatal(hgErr)
	}
	hgBoth := hgAvatarPreviewAuthorizer{Permission.HGMediaInventoryRead, Permission.HGMediaAssetPreview}
	const hgAdmin = "avatar-admin-fixture"
	const hgPath = hgBasePath + "/admin/avatars/preview?"
	for _, hgCase := range []struct {
		name   string                    // 用例描述。
		actor  string                    // 注入由 JWT 认证产生的合成主体，空值表示未登录。
		grants hgAvatarPreviewAuthorizer // 授权替身；非活动管理员即使有权限夹具仍拒绝。
		query  string                    // 预览查询参数，预期只接受规范化数字 ID。
		ref    string                    // 当前头像的合成引用；空值表示没有匹配记录或不得读取。
		readDB bool                      // 是否允许进入用户主键查询。
		status int                       // 预期 HTTP 状态。
	}{
		{"未登录", "", hgBoth, "avatar_id=12", "", false, 401},
		{"非管理员", "regular-user-fixture", hgBoth, "avatar_id=12", "", false, 403},
		{"只有盘点权限", hgAdmin, hgBoth[:1], "avatar_id=12", "", false, 403},
		{"只有预览权限", hgAdmin, hgBoth[1:], "avatar_id=12", "", false, 403},
		{"拒绝路径参数", hgAdmin, hgBoth, "avatar_id=12&path=fixture.png", "", false, 400},
		{"拒绝重复ID", hgAdmin, hgBoth, "avatar_id=12&avatar_id=13", "", false, 400},
		{"拒绝非规范ID", hgAdmin, hgBoth, "avatar_id=012", "", false, 400},
		{"拒绝溢出ID", hgAdmin, hgBoth, "avatar_id=18446744073709551616", "", false, 400},
		{"无当前头像", hgAdmin, hgBoth, "avatar_id=12", "", true, 404},
		{"外链", hgAdmin, hgBoth, "avatar_id=12", "https://example.invalid/uploads/user/" + hgName, true, 404},
		{"非头像目录", hgAdmin, hgBoth, "avatar_id=12", "/uploads/mall/" + hgName, true, 404},
		{"拒绝非规范头像引用", hgAdmin, hgBoth, "avatar_id=12", "/uploads/user/../user/" + hgName, true, 404},
		{"文件不存在", hgAdmin, hgBoth, "avatar_id=12", "/uploads/user/" + hgMissing, true, 404},
		{"拒绝符号链接", hgAdmin, hgBoth, "avatar_id=12", "/uploads/user/" + hgLink, true, 404},
		{"拒绝伪图片", hgAdmin, hgBoth, "avatar_id=12", "/uploads/user/" + hgInvalid, true, 404},
		{"拒绝超出上限", hgAdmin, hgBoth, "avatar_id=12", "/uploads/user/" + hgLarge, true, 404},
		{"双权限预览其他用户头像", hgAdmin, hgBoth, "avatar_id=12", "http://localhost:8080/uploads/user/" + hgName, true, 200},
		{"双权限预览短名头像", hgAdmin, hgBoth, "avatar_id=12", "http://localhost:8080/uploads/" + hgShort, true, 200},
		{"双权限预览历史年月目录头像", hgAdmin, hgBoth, "avatar_id=12", "/uploads/" + hgMonthly, true, 200},
		{"不使用另一布局的同名文件", hgAdmin, hgBoth, "avatar_id=12", "/uploads/ua/21/0.png", true, 404},
		{"拒绝错误分片的头像地址", hgAdmin, hgBoth, "avatar_id=12", "/uploads/ua/202601/22/0.png", true, 404},
	} {
		t.Run(hgCase.name, func(t *testing.T) {
			hgDB, hgMock := hgMockDB(t)
			if hgCase.readDB {
				hgExpect := hgMock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminAvatarRefSQL)).WithArgs(uint64(12))
				if hgCase.ref == "" {
					hgExpect.WillReturnError(sql.ErrNoRows)
				} else {
					hgExpect.WillReturnRows(sqlmock.NewRows([]string{"avatar_url"}).AddRow(hgCase.ref))
				}
			}
			hgModule := http.NewServeMux()
			HGRouter.BindRouteSpecs(hgModule, hgInventoryOnlyRoutes(HGNewHandler(&HGService{db: hgDB})), hgCase.grants)
			hgReq := httptest.NewRequest(http.MethodGet, hgPath+hgCase.query, nil)
			hgReq.Header.Set("X-Role", "super_admin") // 不能用客户端角色头替代 JWT 与 IAM。
			if hgCase.actor != "" {
				hgReq = hgReq.WithContext(context.WithValue(hgReq.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: hgCase.actor}))
			}
			hgResponse := httptest.NewRecorder()
			http.StripPrefix(hgBasePath, hgModule).ServeHTTP(hgResponse, hgReq)
			if hgResponse.Code != hgCase.status {
				t.Fatalf("预期 HTTP %d，实际 %d", hgCase.status, hgResponse.Code)
			}
			if hgCase.status == 200 && (hgResponse.Header().Get("Content-Type") != "image/png" ||
				hgResponse.Header().Get("Cache-Control") != "no-store" ||
				hgResponse.Header().Get("X-Content-Type-Options") != "nosniff" ||
				hgResponse.Header().Get("Content-Disposition") != "" || !bytes.Equal(hgResponse.Body.Bytes(), hgImage.Bytes())) {
				t.Fatal("预览未返回不可缓存的原始图片字节")
			}
			if hgCase.status != 200 && bytes.Contains(hgResponse.Body.Bytes(), []byte("/uploads/")) {
				t.Fatal("失败响应暴露头像的存储引用")
			}
			if hgErr := hgMock.ExpectationsWereMet(); hgErr != nil {
				t.Fatal(hgErr)
			}
		})
	}
}
