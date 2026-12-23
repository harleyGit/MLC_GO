package commerce

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	cfg "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

// hgSimTestDB 使用既有真实集成入口，额外拒绝默认配置与常用 debug 端口。
func hgSimTestDB(t *testing.T, minimum uint64) (*sql.DB, context.Context) {
	t.Helper()
	dir := os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR")
	if dir == "" || os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" {
		t.Skip("必须指定独占隔离配置")
	}
	if os.Getenv("SERVER_ENV") != "debug" {
		t.Fatal("交易集成测试仅允许在隔离 debug 进程运行")
	}
	t.Setenv("MLC_CONFIG_DIR", dir)
	if err := cfg.LoadConfig("debug"); err != nil {
		t.Fatal(err)
	}
	configuration, err := cfg.GetMySQLConfig()
	if err != nil || configuration.Host != "127.0.0.1" || configuration.Port == "3306" {
		t.Fatal("拒绝在非独占数据库运行模拟交易测试")
	}
	db, ctx := hgCommerceLocalDB(t, minimum)
	// 并发请求经同一有限连接池排队，避免测试打开上千连接而先耗尽本机 TCP 资源。
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(12)
	return db, ctx
}

func TestHGSimTradeRepositoryMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	deployment := util.GenerateBusinessID("SIMTEST")
	config := cfg.HGTradeSimulationConfig{DeploymentID: deployment, Environment: cfg.EnvDebug, AcceptNew: true}
	if _, err := HGNewSimTradeStore(ctx, db, "trade-repo-test", config); err == nil {
		t.Fatal("未登记的库不可启用模拟交易")
	}
	if _, err := db.ExecContext(ctx, q.HGSimFixtureRegisterDeploymentSQL, deployment, "debug"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := db.ExecContext(clean, q.HGSimFixtureRemoveDeploymentSQL, deployment); err != nil {
			t.Error(err)
		}
	})
	mismatched := config
	mismatched.Environment = cfg.EnvProd
	if _, err := HGNewSimTradeStore(ctx, db, "trade-repo-test", mismatched); err == nil {
		t.Fatal("不允许用 debug 库启用 prod 模拟进程")
	}
	// 限为一个连接，非 UTC 的会话应在装配时被拒，恢复原会话配置后可使用。
	db.SetMaxOpenConns(1)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureSetTimeZoneSQL, "+08:00")
	if _, err := HGNewSimTradeStore(ctx, db, "trade-repo-test", config); err == nil {
		t.Fatal("非 UTC 会话不能装配模拟交易")
	}
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureSetTimeZoneSQL, "+00:00")
	store, err := HGNewSimTradeStore(ctx, db, "trade-repo-test", config)
	if err != nil {
		t.Fatal(err)
	}
	actor, key, order := util.GenerateBusinessID("SIMBUY"), util.GenerateBusinessID("SIMREQ"), util.GenerateBusinessID("SIMORDER")
	event, topic := util.GenerateBusinessID("SIMEVENT"), "trade-repo-test"
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, statement := range []struct {
			query string
			args  []any
		}{
			{q.HGSimFixtureDeleteCommandsSQL, []any{actor}},
			{q.HGSimFixtureDeleteStateLogSQL, []any{order}},
			{q.HGSimFixtureDeleteOutboxSQL, []any{topic, order}},
			{q.HGSimFixtureDeleteInboxSQL, []any{"sim_trade_test", event}},
		} {
			if _, err = db.ExecContext(clean, statement.query, statement.args...); err != nil {
				t.Error(err)
			}
		}
	})
	request := hgSimCommand{actor: actor, operation: "test", key: key, hash: hgSimHash(order)}
	failure := errors.New("模拟事务回滚")
	write := func(tx *sql.Tx) error {
		if err := hgSimSaveCommand(ctx, tx, request, order); err != nil {
			return err
		}
		change := hgSimChange{order: order, version: 1, action: "created", actor: actor, request: key, to: trade.HGSimPendingPayment}
		return store.hgRecordChange(ctx, tx, change)
	}
	if err = store.hgTransact(ctx, func(tx *sql.Tx) error {
		if err := write(tx); err != nil {
			return err
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("预期事务回滚：%v", err)
	}
	if err = store.hgTransact(ctx, write); err != nil {
		t.Fatal("回滚后使用原键应能成功", err)
	}
	if id, found, err := hgSimReplayCommand(ctx, db, request); err != nil || !found || id != order {
		t.Fatalf("原请求未恢复权威结果：%q %t %v", id, found, err)
	}
	different := request
	different.hash = hgSimHash("changed")
	if _, _, err = hgSimReplayCommand(ctx, db, different); hgerrors.Resolve(err).Code != hgerrors.HGCommonIdempotencyConflict {
		t.Fatal("同键异请求必须冲突")
	}
	var count uint64
	if err = db.QueryRowContext(ctx, q.HGSimFixtureCountOutboxSQL, topic, order).Scan(&count); err != nil || count != 1 {
		t.Fatalf("提交后仅应有一条 Outbox：%d %v", count, err)
	}
	if err = store.hgTransact(ctx, func(tx *sql.Tx) error {
		inserted, err := hgSimClaimInbox(ctx, tx, "sim_trade_test", event)
		if err != nil || !inserted {
			t.Fatalf("首次 Inbox 登记失败：%t %v", inserted, err)
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	for _, first := range []bool{true, false} {
		err = store.hgTransact(ctx, func(tx *sql.Tx) error {
			inserted, err := hgSimClaimInbox(ctx, tx, "sim_trade_test", event)
			if err != nil || inserted != first {
				t.Fatalf("Inbox 回滚及重放不一致：首次=%t，已插入=%t，错误=%v", first, inserted, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
