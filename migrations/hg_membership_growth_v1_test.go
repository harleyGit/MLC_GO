package migrations

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestHGMembershipGrowthV1InstantExpansion 审查兼容期的热表变更边界，实际 MySQL 行为由隔离迁移演练验证。
func TestHGMembershipGrowthV1InstantExpansion(t *testing.T) {
	hgTables := map[string][]string{
		"membership_user_profiles":  {"ledger_seq"},
		"membership_exp_ledgers":    {"seq", "business_date"},
		"membership_daily_counters": {"updated_at"},
	}
	hgHotTables := `(?:membership_user_profiles|membership_exp_ledgers|membership_daily_counters)`
	hgHotWrite := regexp.MustCompile(`(?im)^\s*(?:UPDATE|INSERT\s+INTO|DELETE\s+FROM|DROP\s+TABLE|TRUNCATE\s+TABLE)\s+` + hgHotTables + `\b`)
	for _, hgDirection := range []string{"up", "down"} {
		t.Run(hgDirection, func(t *testing.T) {
			hgContent, hgErr := os.ReadFile("000137_membership_growth_v1." + hgDirection + ".sql")
			if hgErr != nil {
				t.Fatal(hgErr)
			}
			hgSQL := string(hgContent)
			if hgHotWrite.MatchString(hgSQL) {
				t.Fatal("兼容迁移不得写入或删除既有热表数据")
			}
			for hgTable, hgColumns := range hgTables {
				hgAlter := regexp.MustCompile(`(?ms)^ALTER TABLE ` + hgTable + `\b([^;]+);`)
				hgMatches := hgAlter.FindAllStringSubmatch(hgSQL, -1)
				if len(hgMatches) != 1 {
					t.Errorf("%s 必须只执行一次兼容列变更，实际有 %d 条 ALTER", hgTable, len(hgMatches))
					continue
				}
				hgBody := hgMatches[0][1]
				if !strings.Contains(hgBody, "ALGORITHM=INSTANT") {
					t.Errorf("%s 必须以 INSTANT 算法变更兼容列", hgTable)
				}
				for _, hgColumn := range hgColumns {
					hgExpected := `DROP COLUMN ` + hgColumn + `\b`
					if hgDirection == "up" {
						hgExpected = `ADD COLUMN ` + hgColumn + `\b[^\n]+ NULL DEFAULT NULL\b`
					}
					if !regexp.MustCompile(hgExpected).MatchString(hgBody) {
						t.Errorf("%s.%s 缺少预期的兼容列变更", hgTable, hgColumn)
					}
				}
			}
		})
	}
}
