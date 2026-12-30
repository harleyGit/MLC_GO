package HGRouterPackage

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/handler"
	"MLC_GO/internal/modules/membership/repository"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGMembershipRouteCatalogGuardAndRootPrefix(t *testing.T) {
	session := hgConfigureDeleteFenceTest(t)
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := http.NewServeMux()
	group := HGNewMembershipRouteGroup(handler.HGNewHandler(repository.HGNewRepository(db, ""), time.UTC))
	root.Handle(HGMembershipModuleBasePath+"/", http.StripPrefix(HGMembershipModuleBasePath, group))
	catalog := HGMembershipRouteCatalog()
	if len(catalog) != 4 {
		t.Fatalf("会员路由目录数量错误：%d", len(catalog))
	}
	for _, item := range catalog {
		if !item.NeedAuth || !strings.HasPrefix(item.Path, HGMembershipModuleBasePath+"/") {
			t.Errorf("会员路由未声明本人鉴权或路径错误：%+v", item)
			continue
		}
		path := strings.TrimPrefix(item.Path, HGMembershipModuleBasePath)
		request := hgSignedPermissionRequest(t, item.Method, path, "")
		request.URL.Path = item.Path
		writer := httptest.NewRecorder()
		root.ServeHTTP(writer, request)
		if writer.Code != http.StatusUnauthorized {
			t.Errorf("未登录会员请求未拒绝：%s %s 返回 %d", item.Method, item.Path, writer.Code)
		}
	}

	request := hgSignedPermissionRequest(t, http.MethodGet, "/me/profile", "valid")
	request.URL.Path = HGMembershipModuleBasePath + "/me/profile"
	hgExpectActivePermissionSession(session)
	mock.ExpectQuery(q.HGMembershipProfileSQL).WithArgs("trusted-user").WillReturnRows(sqlmock.NewRows(
		[]string{"user_id", "experience", "level", "level_config_version", "version"}).AddRow("trusted-user", 100, 1, 1, 1))
	mock.ExpectQuery(q.HGMembershipLevelsSQL).WillReturnRows(sqlmock.NewRows(
		[]string{"config_version", "level", "level_name", "minimum_experience"}).
		AddRow(1, 0, "初始", 0).AddRow(1, 1, "新星", 100).AddRow(1, 2, "活跃", 500).
		AddRow(1, 3, "进阶", 1500).AddRow(1, 4, "资深", 5000).AddRow(1, 5, "精英", 15000).AddRow(1, 6, "荣耀", 50000))
	writer := httptest.NewRecorder()
	root.ServeHTTP(writer, request)
	var response struct {
		Result struct {
			Experience string `json:"experience"` // 旧响应信封中返回的十进制整数 EXP。
		} `json:"result"` // 已认证的本人结果。
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil || writer.Code != http.StatusOK || response.Result.Experience != "100" {
		t.Fatalf("有效签名和 JWT 未读取本人状态：状态 %d，解析错误 %v", writer.Code, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := session.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
