package migrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestHGMembershipSubscriptionV1Schema 在显式指定的隔离 MySQL socket 上新建合成库，验证旧数据升级、业务键与回退保护。
func TestHGMembershipSubscriptionV1Schema(t *testing.T) {
	hgSocket := os.Getenv("MLC_MEMBERSHIP_SCHEMA_TEST_SOCKET")
	if hgSocket == "" {
		t.Skip("需指定隔离 MySQL Unix socket 才执行会员订阅迁移验收")
	}
	hgSocketInfo, hgErr := os.Stat(hgSocket)
	if hgErr != nil || hgSocketInfo.Mode()&os.ModeSocket == 0 {
		t.Fatal("验收连接必须使用存在的 Unix socket")
	}
	hgCtx, hgCancel := context.WithTimeout(context.Background(), time.Minute)
	defer hgCancel()
	hgDBName := fmt.Sprintf("hg_membership_v1_schema_%d_%d", os.Getpid(), time.Now().UnixNano())
	hgCfg := mysql.Config{
		User:            "root",
		Net:             "unix",
		Addr:            hgSocket,
		MultiStatements: true,
		Params:          map[string]string{"time_zone": "'+00:00'"},
	}
	hgAdmin, hgErr := sql.Open("mysql", hgCfg.FormatDSN())
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	defer hgAdmin.Close()
	hgMembershipSchemaExec(t, hgCtx, hgAdmin, "CREATE DATABASE "+hgDBName)
	defer func() {
		hgCleanupCtx, hgCleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer hgCleanupCancel()
		if _, hgErr := hgAdmin.ExecContext(hgCleanupCtx, "DROP DATABASE "+hgDBName); hgErr != nil {
			t.Errorf("清理合成数据库失败：%v", hgErr)
		}
	}()
	hgCfg.DBName = hgDBName
	hgDB, hgErr := sql.Open("mysql", hgCfg.FormatDSN())
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	defer hgDB.Close()
	hgLegacyUp := hgReadMembershipMigration(t, "000136_membership_subscription.up.sql")
	hgUp := hgReadMembershipMigration(t, "000138_membership_subscription_v1.up.sql")
	hgDown := hgReadMembershipMigration(t, "000138_membership_subscription_v1.down.sql")
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgLegacyUp)
	hgMembershipSchemaExec(t, hgCtx, hgDB, `
		INSERT INTO membership_plan_sku (sku_id,plan_code,plan_version) VALUES
		    ('legacy-sku','VIP_30D',1),('legacy-sku-a','VIP_90D',1),('legacy-sku-b','VIP_90D',1);
		INSERT INTO membership_subscriptions (user_id,membership_type,status,effective_at,expire_at,version) VALUES
		    ('legacy-buyer','vip','active','2027-01-01 00:00:00.111','2027-01-31 00:00:00.111',4);
		INSERT INTO membership_order_fulfillment
		    (order_id,order_item_id,fulfillment_key,user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,status) VALUES
		    ('legacy-order','legacy-item','legacy-fulfillment','legacy-buyer','VIP_30D',1,'vip',30,1500,'NEW','COMPLETED');
		INSERT INTO membership_subscription_ledgers
		    (user_id,order_id,order_item_id,fulfillment_key,change_type,membership_type,duration_days,amount_cent,effective_at,expire_at,subscription_version) VALUES
		    ('legacy-buyer','legacy-order','legacy-item','legacy-fulfillment','ACTIVATE','vip',30,1500,'2027-01-01 00:00:00.111','2027-01-31 00:00:00.111',4);
	`)
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgUp)

	// 复核旧字段和未知新字段，当前合并有效期不得伪造为逐笔授权。
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT EXISTS(
		SELECT 1 FROM membership_subscriptions s JOIN membership_subscription_ledgers l ON l.user_id=s.user_id
		JOIN membership_order_fulfillment f ON f.order_id=l.order_id
		WHERE s.user_id='legacy-buyer' AND s.status='active' AND s.version=4 AND s.ledger_seq=0
		  AND s.expire_at='2027-01-31 00:00:00.111' AND s.next_change_at IS NULL
		  AND l.seq IS NULL AND f.status='COMPLETED' AND f.payload_hash IS NULL AND f.grant_id IS NULL
		) AND NOT EXISTS(SELECT 1 FROM membership_subscription_grants)`)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT
		EXISTS(SELECT 1 FROM membership_plan_versions WHERE plan_code='VIP_30D' AND version=1 AND sku_id='legacy-sku'
		       AND legacy_price_cent=1500 AND status='LEGACY' AND effective_at IS NULL AND policy_version IS NULL)
		AND EXISTS(SELECT 1 FROM membership_plan_versions WHERE plan_code='VIP_90D' AND version=1 AND sku_id IS NULL)
		AND EXISTS(SELECT 1 FROM membership_plan_policies WHERE policy_version=1 AND upgrade_rate_cent_per_day=35
		           AND quote_ttl_seconds=300 AND payment_ttl_seconds=900 AND status='DRAFT')`)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT
		GROUP_CONCAT(column_name ORDER BY seq_in_index)='status,next_change_at,user_id'
		FROM information_schema.statistics WHERE table_schema=DATABASE()
		  AND table_name='membership_subscriptions' AND index_name='idx_membership_sub_next_change'`)

	hgTx, hgErr := hgDB.BeginTx(hgCtx, nil)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	defer hgTx.Rollback()
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `UPDATE membership_plan_versions SET sort_order=sort_order+1 WHERE plan_code='VIP_30D' AND version=1`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `DELETE FROM membership_plan_policies WHERE policy_version=1`)
	// 重跑配置种子时已有版本必须原样保留，不能触发更新或新增重复版本。
	hgSeedStart := strings.Index(hgUp, "INSERT INTO membership_plan_policies")
	hgSeedEnd := strings.Index(hgUp, "CREATE TRIGGER trg_membership_plan_policy_no_update")
	if hgSeedStart < 0 || hgSeedEnd <= hgSeedStart {
		t.Fatal("缺少套餐版本种子")
	}
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgUp[hgSeedStart:hgSeedEnd])
	hgMembershipSchemaExec(t, hgCtx, hgTx, `
		INSERT INTO membership_subscription_grants
		    (user_id,grant_id,order_item_id,tier,starts_at,ends_at,status,plan_code,plan_version,price_cent,currency,payload_hash) VALUES
		    ('legacy-buyer','vip-base','vip-item','vip','2027-01-01','2027-01-31','GRANTED','VIP_30D',1,1500,'CNY',REPEAT('g',32));
		INSERT INTO membership_purchase_quotes
		    (user_id,quote_id,commerce_quote_id,plan_code,plan_version,policy_version,sku_id,membership_type,duration_days,quote_kind,price_cent,
		     currency,agreement_version,expected_version,expected_entitlement_end,dependency_grant_id,upgrade_rate_cent_per_day,remaining_seconds,quoted_at,expires_at) VALUES
		    ('legacy-buyer','upgrade-quote','trade-quote','SVIP_30D',1,1,'svip-sku','svip',0,'UPGRADE',350,
		     'CNY','v1',4,'2027-01-31','vip-base',35,864000,'2027-01-21','2027-01-21 00:05:00');
		INSERT INTO membership_reservation_records (user_id,reservation_id,request_key,payload_hash,quote_id,order_key) VALUES
		    ('legacy-buyer','slot-1','request-1',REPEAT('r',32),'upgrade-quote','order-key-1'),
		    ('legacy-buyer','slot-2','request-2',REPEAT('s',32),'next-quote','order-key-2');
		INSERT INTO membership_purchase_reservations (user_id,reservation_id,status,expires_at,expected_version) VALUES
		    ('legacy-buyer','slot-1','RESERVED','2027-01-21 00:15:00',4);
		INSERT INTO membership_subscription_refund_facts (user_id,order_item_id,status,payload_hash,occurred_at) VALUES
		    ('legacy-buyer','refund-first-item','PENDING',REPEAT('f',32),'2027-01-21');
	`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, `INSERT INTO membership_purchase_reservations
		(user_id,reservation_id,status,expires_at,expected_version) VALUES ('legacy-buyer','slot-2','RESERVED','2027-01-21 00:15:00',4)`)
	hgMembershipSchemaExec(t, hgCtx, hgTx, `
		UPDATE membership_reservation_records SET terminal_status='CLOSED',finished_at='2027-01-21 00:15:00',version=2
		WHERE user_id='legacy-buyer' AND reservation_id='slot-1';
		DELETE FROM membership_purchase_reservations WHERE user_id='legacy-buyer';
	`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, `INSERT INTO membership_reservation_records
		(user_id,reservation_id,request_key,payload_hash,quote_id,order_key) VALUES
		('legacy-buyer','slot-3','request-1',REPEAT('x',32),'another-quote','order-key-3')`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, `INSERT INTO membership_subscription_grants
		(user_id,grant_id,order_item_id,tier,starts_at,ends_at,status,plan_code,plan_version,price_cent,currency,payload_hash) VALUES
		('legacy-buyer','duplicate-grant','vip-item','vip','2027-02-01','2027-03-01','GRANTED','VIP_30D',1,1500,'CNY',REPEAT('g',32))`)

	const hgInsertOverlay = `INSERT INTO membership_subscription_overlays
		(user_id,overlay_id,order_item_id,base_grant_id,starts_at,ends_at,status,plan_code,plan_version,policy_version,
		 upgrade_rate_cent_per_day,quoted_at,remaining_seconds,expected_version,price_cent,currency,payload_hash)
		VALUES (? ,?,'upgrade-item','vip-base','2027-01-21 00:01:00','2027-01-31','GRANTED','SVIP_30D',1,1,
		        35,'2027-01-21',864000,4,350,'CNY',REPEAT('o',32))`
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1452, hgInsertOverlay, "other-buyer", "wrong-owner")
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgInsertOverlay, "legacy-buyer", "upgrade-overlay")
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgInsertOverlay, "legacy-buyer", "duplicate-overlay")
	hgMembershipSchemaExec(t, hgCtx, hgTx, `
		INSERT INTO membership_order_fulfillment
		    (order_id,order_item_id,fulfillment_key,user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,status,
		     version,payload_hash,quote_id,policy_version,sku_id,currency,agreement_version,expected_version,expected_entitlement_end,
		     dependency_grant_id,upgrade_rate_cent_per_day,remaining_seconds,quoted_at,overlay_id)
		SELECT 'upgrade-order','upgrade-item','upgrade-fulfillment',user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,'COMPLETED',
		       2,REPEAT('o',32),quote_id,policy_version,sku_id,currency,agreement_version,expected_version,expected_entitlement_end,
		       dependency_grant_id,upgrade_rate_cent_per_day,remaining_seconds,quoted_at,'upgrade-overlay'
		FROM membership_purchase_quotes WHERE user_id='legacy-buyer' AND quote_id='upgrade-quote';
		INSERT INTO membership_subscription_ledgers
		    (user_id,order_id,order_item_id,fulfillment_key,change_type,membership_type,duration_days,amount_cent,effective_at,expire_at,
		     subscription_version,seq,overlay_id) VALUES
		    ('legacy-buyer','upgrade-order','upgrade-item','upgrade-fulfillment','UPGRADE','svip',0,350,'2027-01-21 00:01:00','2027-01-31',5,1,'upgrade-overlay');
	`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, `INSERT INTO membership_order_fulfillment
		(order_id,order_item_id,fulfillment_key,user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,status) VALUES
		('duplicate-order','upgrade-item','duplicate-fulfillment','legacy-buyer','SVIP_30D',1,'svip',30,2500,'NEW','PENDING')`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, `INSERT INTO membership_subscription_ledgers
		(user_id,order_id,fulfillment_key,change_type,membership_type,duration_days,amount_cent,subscription_version,seq) VALUES
		('legacy-buyer','another-order','another-fulfillment','RENEW','svip',30,2500,6,1)`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgDown)
	hgMembershipSchemaExec(t, hgCtx, hgTx, `DROP TEMPORARY TABLE hg_membership_subscription_v1_rollback_guard`)
	if hgErr := hgTx.Rollback(); hgErr != nil {
		t.Fatal(hgErr)
	}

	hgMembershipSchemaExec(t, hgCtx, hgDB, hgDown)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT
		EXISTS(SELECT 1 FROM membership_subscription_ledgers WHERE order_id='legacy-order' AND amount_cent=1500)
		AND NOT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='membership_subscription_grants')
		AND NOT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=DATABASE()
		               AND table_name='membership_subscriptions' AND column_name='next_change_at')`)
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgUp)
}

type hgMembershipSchemaExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func hgReadMembershipMigration(t *testing.T, hgPath string) string {
	t.Helper()
	hgSQL, hgErr := os.ReadFile(hgPath)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	return string(hgSQL)
}

func hgMembershipSchemaExec(t *testing.T, hgCtx context.Context, hgExec hgMembershipSchemaExecutor, hgSQL string, hgArgs ...any) {
	t.Helper()
	if _, hgErr := hgExec.ExecContext(hgCtx, hgSQL, hgArgs...); hgErr != nil {
		t.Fatal(hgErr)
	}
}

func hgMembershipSchemaReject(t *testing.T, hgCtx context.Context, hgExec hgMembershipSchemaExecutor, hgCode uint16, hgSQL string, hgArgs ...any) {
	t.Helper()
	_, hgErr := hgExec.ExecContext(hgCtx, hgSQL, hgArgs...)
	var hgMySQL *mysql.MySQLError
	if !errors.As(hgErr, &hgMySQL) || hgMySQL.Number != hgCode {
		t.Fatalf("期待 MySQL 拒绝代码 %d，实际为 %v", hgCode, hgErr)
	}
}

func hgAssertMembershipSchemaCondition(t *testing.T, hgCtx context.Context, hgDB *sql.DB, hgSQL string) {
	t.Helper()
	var hgOK bool
	if hgErr := hgDB.QueryRowContext(hgCtx, hgSQL).Scan(&hgOK); hgErr != nil {
		t.Fatal(hgErr)
	}
	if !hgOK {
		t.Fatalf("合成数据断言失败：%s", hgSQL)
	}
}
