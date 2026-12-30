package HGUserModulePackage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hgmembership "MLC_GO/internal/modules/membership/repository"
	hguser "MLC_GO/internal/modules/user/model"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgutil "MLC_GO/internal/pkg/utils"

	"github.com/go-sql-driver/mysql"
	"github.com/spf13/viper"
)

func TestHGUserRegistrationMembershipMySQL(t *testing.T) {
	hgDB, hgCtx := hgRegistrationTestDB(t)
	const hgLoadedEnvKey = "runtime.loaded_env"
	hgPrevious := viper.Get(hgLoadedEnvKey)
	t.Cleanup(func() { viper.Set(hgLoadedEnvKey, hgPrevious) })
	t.Setenv("SERVER_ENV", "debug")
	viper.Set(hgLoadedEnvKey, "debug")

	t.Run("显式开启时提交用户和LV0快照", func(t *testing.T) {
		t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
		hgUser := hgRegistrationTestUser(t, hgDB)
		hgRepo := hgNewRegistrationUserRepo(hgDB)
		if err := hgRepo.Insert(hgCtx, hgUser); err != nil {
			t.Fatal(err)
		}
		hgStoredUser, err := hgRepo.GetByUserID(hgCtx, hgUser.UserID.String)
		if err != nil || hgUser.ID == 0 || hgStoredUser.ID != hgUser.ID {
			t.Fatalf("用户未提交或未回填正确主键：%d %d %v", hgUser.ID, hgStoredUser.ID, err)
		}

		// 直接读取快照表，避免历史用户的虚拟 LV0 掩盖初始化缺失。
		var hgSnapshotID string
		var hgEXP, hgLevel, hgConfigVersion, hgVersion uint64
		err = hgDB.QueryRowContext(hgCtx, q.HGMembershipProfileForRewardSQL, hgUser.UserID.String).
			Scan(&hgSnapshotID, &hgEXP, &hgLevel, &hgConfigVersion, &hgVersion)
		if err != nil {
			t.Fatal(err)
		}
		hgLevels, err := hgmembership.HGNewRepository(hgDB, "").HGLevels(hgCtx)
		if err != nil {
			t.Fatal(err)
		}
		if hgSnapshotID != hgUser.UserID.String || hgEXP != 0 || hgLevel != 0 || hgVersion != 0 || hgConfigVersion != hgLevels[0].Version {
			t.Fatalf("初始快照错误：user_id=%s EXP=%d level=%d version=%d config_version=%d", hgSnapshotID, hgEXP, hgLevel, hgVersion, hgConfigVersion)
		}
	})

	t.Run("未显式开启时仅提交用户", func(t *testing.T) {
		t.Setenv("MLC_MEMBERSHIP_ENABLED", "false")
		hgUser := hgRegistrationTestUser(t, hgDB)
		if err := hgNewRegistrationUserRepo(hgDB).Insert(hgCtx, hgUser); err != nil || hgUser.ID == 0 {
			t.Fatalf("普通注册失败或未回填主键：%d %v", hgUser.ID, err)
		}
		hgAssertRegistrationSnapshotAbsent(t, hgCtx, hgDB, hgUser.UserID.String)
	})

	t.Run("缺少生效等级时回滚用户", func(t *testing.T) {
		t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
		hgUser := hgRegistrationTestUser(t, hgDB)
		if _, err := hgDB.ExecContext(hgCtx, q.HGMembershipRegistrationFixtureNoCurrentSQL); err != nil {
			t.Fatal(err)
		}
		hgRepo := hgNewRegistrationUserRepo(hgDB)
		if err := hgRepo.Insert(hgCtx, hgUser); err == nil || hgUser.ID != 0 {
			t.Fatalf("会员快照缺失时注册未失败或回填了未提交的主键：%d %v", hgUser.ID, err)
		}
		if _, err := hgRepo.GetByUserID(hgCtx, hgUser.UserID.String); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("注册失败后用户仍存在或查询异常：%v", err)
		}
		hgAssertRegistrationSnapshotAbsent(t, hgCtx, hgDB, hgUser.UserID.String)
	})
}

func hgRegistrationTestDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	hgSocket := os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET")
	if hgSocket == "" {
		t.Skip("需要指定本地独立 MySQL 验收 socket")
	}
	hgResolved, err := filepath.EvalSymlinks(hgSocket)
	if err != nil || filepath.Base(hgResolved) != "m.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(hgResolved)), "mlc-membership.") {
		t.Fatal("仅支持专用隔离验收目录中的 MySQL socket")
	}
	hgInfo, err := os.Stat(hgResolved)
	if err != nil || hgInfo.Mode()&os.ModeSocket == 0 {
		t.Fatal("验收路径必须是 Unix socket", err)
	}
	hgDSN := mysql.Config{User: "root", Net: "unix", Addr: hgResolved, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	hgDB, err := sql.Open("mysql", hgDSN.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hgDB.Close() })
	hgDB.SetMaxOpenConns(1) // 临时表只对当前连接可见，关闭连接即清理。
	hgCtx, hgCancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(hgCancel)
	var hgIsolated bool
	if err := hgDB.QueryRowContext(hgCtx, q.HGMembershipFixtureIsolatedSQL, filepath.Join(filepath.Dir(hgResolved), "mysql")+"/").Scan(&hgIsolated); err != nil || !hgIsolated {
		t.Fatal("未确认独立 MySQL 数据目录、禁用 TCP 和严格 SQL 模式", err)
	}
	return hgDB, hgCtx
}

func hgRegistrationTestUser(t *testing.T, hgDB *sql.DB) *hguser.HGUserModel {
	t.Helper()
	hgID := hgutil.GenerateBusinessID("HG_MEMBER_REG_FIXTURE")
	t.Cleanup(func() {
		hgCtx, hgCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer hgCancel()
		if _, err := hgDB.ExecContext(hgCtx, q.HGMembershipRegistrationFixtureDeleteProfileSQL, hgID); err != nil {
			t.Error(err)
		}
		if _, err := hgDB.ExecContext(hgCtx, q.DeleteUserSQL, hgID); err != nil {
			t.Error(err)
		}
	})
	return &hguser.HGUserModel{
		UserID:       sql.NullString{String: hgID, Valid: true},
		Username:     sql.NullString{String: hgID, Valid: true},
		PasswordHash: sql.NullString{String: "fixture", Valid: true},
		Salt:         sql.NullString{String: "fixture", Valid: true},
	}
}

func hgAssertRegistrationSnapshotAbsent(t *testing.T, hgCtx context.Context, hgDB *sql.DB, hgUserID string) {
	t.Helper()
	var hgSnapshotID string
	var hgEXP, hgLevel, hgConfigVersion, hgVersion uint64
	if err := hgDB.QueryRowContext(hgCtx, q.HGMembershipProfileForRewardSQL, hgUserID).
		Scan(&hgSnapshotID, &hgEXP, &hgLevel, &hgConfigVersion, &hgVersion); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("预期没有已物化的会员快照，得到 %v", err)
	}
}
