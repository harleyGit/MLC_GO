package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestHGMembershipBenefitsV1Schema 只在指定的独立 MySQL 实例创建合成库，验证旧成长事件、权益幂等和回退边界。
func TestHGMembershipBenefitsV1Schema(t *testing.T) {
	hgSocket := os.Getenv("MLC_MEMBERSHIP_SCHEMA_TEST_SOCKET")
	if hgSocket == "" {
		t.Skip("需指定隔离 MySQL Unix socket 才执行会员权益迁移验收")
	}
	hgInfo, hgErr := os.Stat(hgSocket)
	if hgErr != nil || hgInfo.Mode()&os.ModeSocket == 0 {
		t.Fatal("验收连接必须使用存在的 Unix socket")
	}
	hgCtx, hgCancel := context.WithTimeout(context.Background(), time.Minute)
	defer hgCancel()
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
	hgAssertMembershipSchemaCondition(t, hgCtx, hgAdmin, `SELECT @@skip_networking=1 AND @@time_zone='+00:00'`)
	hgCfg.DBName = fmt.Sprintf("hg_membership_benefits_%d_%d", os.Getpid(), time.Now().UnixNano())
	hgMembershipSchemaExec(t, hgCtx, hgAdmin, "CREATE DATABASE "+hgCfg.DBName)
	defer func() {
		hgCleanupCtx, hgCleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer hgCleanupCancel()
		if _, hgErr := hgAdmin.ExecContext(hgCleanupCtx, "DROP DATABASE "+hgCfg.DBName); hgErr != nil {
			t.Errorf("清理合成数据库失败：%v", hgErr)
		}
	}()
	hgDB, hgErr := sql.Open("mysql", hgCfg.FormatDSN())
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	defer hgDB.Close()
	hgUp := hgReadMembershipMigration(t, "000139_membership_benefits_v1.up.sql")
	hgDown := hgReadMembershipMigration(t, "000139_membership_benefits_v1.down.sql")
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgReadMembershipMigration(t, "000133_membership_growth_foundation.up.sql"))
	const hgLegacyWrite = `INSERT INTO membership_event_inbox(user_id,event_id,grant_key,created_at) VALUES ('buyer',?,REPEAT('g',32),UTC_TIMESTAMP(3))`
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgLegacyWrite, "before")
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgUp)
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgLegacyWrite, "after")
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT COUNT(*)=2 FROM membership_event_inbox
		WHERE user_id='buyer' AND grant_key=REPEAT('g',32) AND consumer_name='membership_growth' AND status='processed'
		  AND payload_hash IS NULL AND processed_at IS NULL AND topic IS NULL AND partition_id IS NULL AND offset_id IS NULL`)
	hgMembershipSchemaReject(t, hgCtx, hgDB, 1062, hgLegacyWrite, "before")
	hgMembershipSchemaReject(t, hgCtx, hgDB, 1644, `UPDATE membership_event_inbox SET topic='events' WHERE user_id='buyer' AND event_id='after'`)
	const hgIndependentConsumer = `INSERT INTO membership_event_inbox(user_id,consumer_name,event_id,grant_key,payload_hash,processed_at)
		VALUES ('buyer','membership_subscription','after',REPEAT('g',32),REPEAT('h',32),UTC_TIMESTAMP(3))`
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgIndependentConsumer)
	hgMembershipSchemaReject(t, hgCtx, hgDB, 1062, hgIndependentConsumer)
	hgMembershipSchemaExec(t, hgCtx, hgDB, `DELETE FROM membership_event_inbox WHERE user_id='buyer' AND consumer_name='membership_subscription' AND event_id='after'`)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT
		(SELECT COUNT(*) FROM membership_benefit_configs WHERE status='disabled')=10
		AND (SELECT COUNT(*) FROM membership_benefit_bindings)=36
		AND (SELECT COUNT(*) FROM membership_benefit_bindings WHERE benefit_code IN ('monthly_coupon','monthly_shipping_coupon')
		    AND ((target_code='vip' AND policy_json->>'$.quantity'='2') OR (target_code='svip' AND policy_json->>'$.quantity'='5')))=4
		AND NOT EXISTS(SELECT 1 FROM membership_user_benefits)
		AND NOT EXISTS(SELECT 1 FROM membership_benefit_period_grants)
		AND NOT EXISTS(SELECT 1 FROM membership_benefit_usages)`)

	// 发布和核销样例在同一事务中回滚，避免影响后续的纯兼容回退演练。
	hgTx, hgErr := hgDB.BeginTx(hgCtx, nil)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	defer hgTx.Rollback()
	hgMembershipSchemaReject(t, hgCtx, hgTx, 3819, `UPDATE membership_config_releases SET approver=author,approval_id=1 WHERE config_type='benefit'`)
	hgMembershipSchemaExec(t, hgCtx, hgTx, `UPDATE membership_config_releases SET status='published',approver='reviewer',approval_id=1,
		published_at=UTC_TIMESTAMP(3),revision=2 WHERE config_type='benefit'`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `UPDATE membership_benefit_configs SET status='enabled' WHERE benefit_code='monthly_coupon'`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `DELETE FROM membership_benefit_bindings WHERE benefit_code='identity_badge'`)
	// 在外层测试事务内重放种子语句，避免内部提交保留合成发布记录。
	_, hgSeed, hgFound := strings.Cut(hgUp, "START TRANSACTION;")
	if !hgFound || !strings.Contains(hgSeed, "COMMIT;") {
		t.Fatal("缺少独立的权益种子事务")
	}
	hgSeed, _, _ = strings.Cut(hgSeed, "COMMIT;")
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgSeed)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `UPDATE membership_config_releases SET status='draft',published_at=NULL WHERE config_type='benefit'`)
	hgMembershipSchemaExec(t, hgCtx, hgTx, `INSERT INTO membership_benefit_period_grants(user_id,benefit_code,period_key,total_granted)
		VALUES ('buyer','monthly_coupon','month:2026-12',2)`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `UPDATE membership_benefit_period_grants SET total_granted=1,version=2 WHERE user_id='buyer'`)
	const hgIssue = `INSERT INTO membership_user_benefits
		(user_id,benefit_id,benefit_code,config_version,period_key,occurrence_key,total_count,used_count,starts_at,expires_at,state,issued_at)
		VALUES ('buyer',?,'monthly_coupon',1,'month:2026-12','grant-1',2,1,'2026-12-01','2027-01-01','issued','2026-12-01')`
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgIssue, "instance-1")
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgIssue, "instance-2")
	hgMembershipSchemaReject(t, hgCtx, hgTx, 3819, `UPDATE membership_user_benefits SET reserved_count=1,revoked_unused=1 WHERE user_id='buyer'`)
	const hgReserve = `INSERT INTO membership_benefit_usages
		(user_id,usage_id,benefit_id,business_key,request_hash,quantity,decision_snapshot,expires_at)
		VALUES (?,?,'instance-1','order-1',REPEAT('r',32),1,JSON_OBJECT(),UTC_TIMESTAMP(3)+INTERVAL 1 DAY)`
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgReserve, "buyer", "usage-1")
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgReserve, "buyer", "usage-2")
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1452, hgReserve, "other-buyer", "usage-1")
	hgMembershipSchemaExec(t, hgCtx, hgTx, `UPDATE membership_benefit_usages SET state='confirmed',version=2 WHERE user_id='buyer' AND usage_id='usage-1'`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1644, `UPDATE membership_benefit_usages SET state='released',version=3 WHERE user_id='buyer' AND usage_id='usage-1'`)
	const hgLedger = `INSERT INTO membership_benefit_usage_ledgers (user_id,usage_id,operation_key,usage_version,action,quantity)
		VALUES ('buyer','usage-1','reserve-key',1,'reserve',1)`
	hgMembershipSchemaExec(t, hgCtx, hgTx, hgLedger)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgLedger)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 3819, `INSERT INTO membership_archive_manifests
		(manifest_id,range_id,shard_id,dataset,seq_from,seq_to,schema_version,state) VALUES ('m1','r1',1,'usage',1,2,1,'committed')`)
	hgMembershipSchemaReject(t, hgCtx, hgTx, 1062, hgDown)
	hgMembershipSchemaExec(t, hgCtx, hgTx, `DROP TEMPORARY TABLE hg_membership_benefit_v1_rollback_guard`)
	if hgErr := hgTx.Rollback(); hgErr != nil {
		t.Fatal(hgErr)
	}

	hgMembershipSchemaExec(t, hgCtx, hgDB, hgDown)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT
		(SELECT COUNT(*) FROM membership_event_inbox WHERE user_id='buyer' AND grant_key=REPEAT('g',32))=2
		AND (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='membership_event_inbox')=4
		AND NOT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='membership_benefit_configs')`)
	hgMembershipSchemaExec(t, hgCtx, hgDB, hgUp)
}
