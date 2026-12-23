package module

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	module "MLC_GO/internal/handler"
	"MLC_GO/internal/modules/iam"
	config "MLC_GO/internal/pkg/config"
	mysql "MLC_GO/internal/pkg/mysql"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/pkg/permission"
	hgredis "MLC_GO/internal/pkg/redis"
)

// TestHGSimDebugMenuAccess 只读检查本机当前部署及指定主体的实际 IAM 菜单授权，不签发登录态、不创建测试账号。
func TestHGSimDebugMenuAccess(t *testing.T) {
	hgActor := os.Getenv("MLC_DEBUG_TRADE_CHECK_USER")
	if hgActor == "" || os.Getenv("SERVER_ENV") != "debug" || os.Getenv("MLC_CONFIG_DIR") == "" {
		t.Skip("需显式提供 debug 配置根和被核对的本人用户 ID")
	}
	if err := config.HGInitBusinessRuntimeEnv(); err != nil {
		t.Fatal(err)
	}
	if err := config.LoadConfig("debug"); err != nil {
		t.Fatal(err)
	}
	hgCfg, err := config.GetMySQLConfig()
	if err != nil || hgCfg.Host != "127.0.0.1" {
		t.Fatal("仅核对本机 debug 数据库")
	}
	hgRedisConfig, err := config.GetRedisConfig()
	if err != nil || hgRedisConfig.Host != "127.0.0.1" && hgRedisConfig.Host != "localhost" {
		t.Fatal("仅核对本机 debug Redis")
	}
	hgCtx, hgStop := context.WithTimeout(context.Background(), 10*time.Second)
	defer hgStop()
	hgManager, err := mysql.NewSQLManager()
	if err != nil {
		t.Fatal(err)
	}
	defer hgManager.Close()
	hgPool := hgManager.HGSimulationDB()
	if hgPool == nil || hgPool == hgManager.GetSQLDB() {
		t.Fatal("模拟交易缺少专用 UTC 连接池")
	}
	// 保持第一条连接被占用，保证第二次从驱动建立新会话同样使用 UTC。
	for range 2 {
		hgConn, err := hgPool.Conn(hgCtx)
		if err != nil {
			t.Fatal(err)
		}
		defer hgConn.Close()
		var hgUTC bool
		if err := hgConn.QueryRowContext(hgCtx, q.HGSimUTCConfigSQL).Scan(&hgUTC); err != nil || !hgUTC {
			t.Fatal("新建的模拟交易会话时区不符")
		}
	}
	hgCache, err := hgredis.NewRedisServiceWithError(hgCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer hgCache.Close()
	hgOld := module.GetRegisteredModules()
	module.ClearModules()
	defer func() { module.ClearModules(); module.RegisterModule(hgOld...) }()
	hgFormal, hgSim := HGRegisterModules(hgManager, hgCache)
	if hgFormal != nil || hgSim == nil {
		t.Fatal("未装配模拟交易，或混用了正式渠道")
	}
	hgKafka, _, err := config.GetKafkaConfig()
	if err != nil || !hgKafka.Business.Consumers.CommerceSimulation.Enabled {
		t.Fatal("模拟交易投影缺少配置")
	}
	hgIAM := iam.NewHGService(iam.NewHGRepository(hgManager.GetSQLDB()))
	hgAuth := hgCommerceAuthorizer{db: hgManager.GetSQLDB(), iam: hgIAM, platform: iam.NewHGAssetAuthorizer(hgIAM)}
	hgSnapshot, err := hgIAM.AccessSnapshot(hgCtx, hgActor)
	if err != nil || !slices.Contains(hgSnapshot.Roles, "super_admin") {
		t.Fatal("当前主体缺少有效超级管理员授权快照")
	}
	for _, hgCode := range []permission.HGPermission{permission.HGSimBankRead, permission.HGSimTradeCarrierWrite, permission.HGSimTradeOpsRead} {
		hgGrant := iam.HGAccessGrant{Permission: string(hgCode), ScopeType: "global"}
		hgAllowed, err := hgAuth.HasAssetPermission(hgCtx, hgActor, string(hgCode))
		if err != nil || !hgAllowed || !slices.Contains(hgSnapshot.Grants, hgGrant) {
			t.Fatalf("快照或后端准入不满足 %s", hgCode)
		}
		t.Logf("菜单快照和实际路由授权均通过 %s", hgCode)
	}
}
