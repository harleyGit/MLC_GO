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
	if len(catalog) != 11 {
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

func TestHGMembershipTasksRouteGuardAndView(t *testing.T) {
	session := hgConfigureDeleteFenceTest(t)
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	zone := time.FixedZone("CST", 8*3600)
	root := http.NewServeMux()
	group := HGNewMembershipRouteGroup(handler.HGNewHandler(repository.HGNewRepository(db, ""), zone))
	root.Handle(HGMembershipModuleBasePath+"/", http.StripPrefix(HGMembershipModuleBasePath, group))

	request := hgSignedPermissionRequest(t, http.MethodGet, "/me/tasks", "valid")
	request.URL.Path = HGMembershipModuleBasePath + "/me/tasks"
	hgExpectActivePermissionSession(session)
	now := time.Date(2025, 3, 8, 1, 0, 0, 0, time.UTC)
	mock.ExpectQuery(q.HGMembershipTasksNowSQL).WithArgs("trusted-user").WillReturnRows(
		sqlmock.NewRows([]string{"user_id", "now"}).AddRow("trusted-user", now))
	mock.ExpectQuery(q.HGMembershipCheckInDaysSQL).WithArgs("trusted-user", "2025-03-02", "2025-03-08").WillReturnRows(
		sqlmock.NewRows([]string{"business_date", "checkin_cycle_days"}).
			AddRow(time.Date(2025, 3, 8, 0, 0, 0, 0, time.UTC), 3).
			AddRow(time.Date(2025, 3, 7, 0, 0, 0, 0, time.UTC), 2).
			AddRow(time.Date(2025, 3, 6, 0, 0, 0, 0, time.UTC), 1))
	ruleColumns := []string{"rule_code", "rule_version", "rule_name", "reward_exp", "spend_step_cent", "period_type", "max_daily_count", "max_daily_exp", "enabled"}
	mock.ExpectQuery(q.HGMembershipRuleSQL).WithArgs("daily_checkin", now).WillReturnRows(
		sqlmock.NewRows(ruleColumns).AddRow("daily_checkin", 1, "每日签到", 5, 0, "DAILY", 1, 5, true))
	mock.ExpectQuery(q.HGMembershipDailyRuleSQL).WithArgs("trusted-user", "2025-03-08", "daily_checkin").WillReturnRows(
		sqlmock.NewRows([]string{"grant_count", "earned_exp"}).AddRow(1, 5))
	mock.ExpectQuery(q.HGMembershipRuleSQL).WithArgs("continuous_checkin", now).WillReturnRows(
		sqlmock.NewRows(ruleColumns).AddRow("continuous_checkin", 1, "连续签到七天", 20, 0, "SOURCE", 1, 20, true))
	mock.ExpectQuery(q.HGMembershipDailyRuleSQL).WithArgs("trusted-user", "2025-03-08", "continuous_checkin").WillReturnRows(
		sqlmock.NewRows([]string{"grant_count", "earned_exp"}))

	writer := httptest.NewRecorder()
	root.ServeHTTP(writer, request)
	var response struct {
		Result []struct {
			RuleCode       string `json:"rule_code"`        // 规则编码。
			Current        uint32 `json:"current"`          // 当前进度。
			Target         uint32 `json:"target"`           // 目标进度。
			EarnedEXP      string `json:"earned_today_exp"` // 当日已获 EXP 字符串。
			CompletedToday bool   `json:"completed_today"`  // 今日是否完成。
		} `json:"result"` // 已认证本人任务列表。
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil || writer.Code != http.StatusOK {
		t.Fatalf("本人任务接口状态错误：%d body=%s err=%v", writer.Code, writer.Body.String(), err)
	}
	if len(response.Result) != 2 || response.Result[0].RuleCode != "daily_checkin" || !response.Result[0].CompletedToday ||
		response.Result[0].EarnedEXP != "5" || response.Result[1].RuleCode != "continuous_checkin" ||
		response.Result[1].Current != 3 || response.Result[1].Target != 7 {
		t.Fatalf("本人任务响应不符合真实状态：%+v", response.Result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := session.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
