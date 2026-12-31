package migrations

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestHGMembershipFullSchema 验证实际迁移链的用户级幂等索引、主键顺序和业务归属字段。
func TestHGMembershipFullSchema(t *testing.T) {
	hgSocket := os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET")
	if hgSocket == "" {
		t.Skip("需要独立 MySQL 完整迁移链")
	}
	hgPath, err := filepath.EvalSymlinks(hgSocket)
	if err != nil || filepath.Base(hgPath) != "m.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(hgPath)), "mlc-membership.") {
		t.Fatal("只接受会员验收实例的 Unix socket")
	}
	hgDSN := mysql.Config{User: "root", Net: "unix", Addr: hgPath, DBName: "HG_MLC_DB"}
	hgDB, err := sql.Open("mysql", hgDSN.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer hgDB.Close()
	hgCtx, hgCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer hgCancel()
	var hgIsolated bool
	if err := hgDB.QueryRowContext(hgCtx, `SELECT @@datadir=? AND @@skip_networking=1 AND @@time_zone='+00:00'`, filepath.Join(filepath.Dir(hgPath), "mysql")+"/").Scan(&hgIsolated); err != nil || !hgIsolated {
		t.Fatal("验收库目录、网络或时区不符合隔离要求", err)
	}
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT version>=142 AND dirty=0 FROM schema_migrations`)
	hgAssertMembershipSchemaCondition(t, hgCtx, hgDB, `SELECT COUNT(*)=0 FROM information_schema.columns
		WHERE table_schema=DATABASE() AND table_name LIKE 'membership\\_%' AND column_name='user_id'
		AND (column_type<>'varchar(255)' OR collation_name<>'utf8mb4_general_ci')`)
	hgIndexes := []struct {
		table   string // 真实物理表名。
		index   string // 约束或查询索引名称。
		columns string // 按索引位置排列的列名。
		unique  bool   // 是否具有唯一性约束。
	}{
		{"membership_user_profiles", "PRIMARY", "user_id", true},
		{"membership_daily_counters", "PRIMARY", "user_id,business_date,rule_code", true},
		{"membership_exp_ledgers", "uk_membership_exp_grant", "user_id,grant_key", true},
		{"membership_exp_ledgers", "uk_membership_exp_user_seq", "user_id,seq", true},
		{"membership_exp_ledgers", "idx_membership_exp_user_time", "user_id,created_at,seq", false},
		{"membership_growth_grants", "PRIMARY", "user_id,grant_key", true},
		{"membership_growth_reversals", "PRIMARY", "user_id,reversal_key", true},
		{"membership_growth_reversals", "idx_membership_growth_reversal_grant", "user_id,original_grant_key", false},
		{"membership_checkins", "PRIMARY", "user_id,business_date", true},
		{"membership_streaks", "PRIMARY", "user_id", true},
		{"membership_event_inbox", "PRIMARY", "user_id,consumer_name,event_id", true},
		{"membership_purchase_reservations", "PRIMARY", "user_id", true},
		{"membership_reservation_records", "uk_membership_reservation_request", "user_id,request_key", true},
		{"membership_purchase_quotes", "uk_membership_quote_order_key", "user_id,consumed_order_key", true},
		{"membership_subscription_grants", "uk_membership_sub_grant_item", "user_id,order_item_id", true},
		{"membership_subscription_overlays", "idx_membership_sub_overlay_base", "user_id,base_grant_id", false},
		{"membership_subscriptions", "idx_membership_sub_next_change", "status,next_change_at,user_id", false},
		{"membership_subscription_ledgers", "uk_membership_sub_ledger_seq", "user_id,seq", true},
		{"membership_order_fulfillment", "uk_membership_fulfillment_item", "order_item_id", true},
		{"membership_order_fulfillment", "idx_membership_fulfillment_retry_user", "status,next_attempt_at,user_id,order_id", false},
		{"membership_benefit_period_grants", "PRIMARY", "user_id,benefit_code,period_key", true},
		{"membership_user_benefits", "uk_membership_benefit_occurrence", "user_id,occurrence_key", true},
		{"membership_benefit_usages", "uk_membership_benefit_business", "user_id,business_key", true},
		{"membership_benefit_usage_ledgers", "PRIMARY", "user_id,usage_id,operation_key", true},
		{"membership_archive_manifests", "uk_membership_archive_range", "shard_id,dataset,range_id", true},
		{"membership_config_releases", "uk_membership_config_release_version", "config_type,version", true},
		{"outbox_event", "uk_event_id", "event_id", true},
	}
	for _, hgIndex := range hgIndexes {
		var hgColumns string
		var hgUnique bool
		err := hgDB.QueryRowContext(hgCtx, `SELECT GROUP_CONCAT(column_name ORDER BY seq_in_index), MAX(non_unique)=0
			FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=? AND is_visible='YES'`, hgIndex.table, hgIndex.index).Scan(&hgColumns, &hgUnique)
		if err != nil || hgColumns != hgIndex.columns || hgUnique != hgIndex.unique {
			t.Errorf("索引 %+v 实际列 %q，唯一 %t，错误 %v", hgIndex, hgColumns, hgUnique, err)
		}
	}
	t.Logf("已核对 %d 个主键、业务唯一键及查询索引", len(hgIndexes))
}
