package repository

import (
	"database/sql"
	"testing"
	"time"
)

func TestHGStreakTaskRegression(t *testing.T) {
	base, _ := time.ParseInLocation(time.DateOnly, "2025-04-07", time.UTC) // 周一，前六天均连续签到但无存储 cycle 值。
	days := make(map[string]sql.NullInt64)
	for i := 1; i <= 6; i++ {
		days[base.AddDate(0, 0, -i).Format(time.DateOnly)] = sql.NullInt64{}
	}
	if got := hgResolveCycleDay(base, days); got != 7 {
		t.Fatalf("七行回溯（含第 6 个偏移日）应得到第 7 天，实际 %d", got)
	}
	// 中间真正漏签（map 缺少该日期）时链条必须断开。
	delete(days, base.AddDate(0, 0, -3).Format(time.DateOnly))
	if got := hgResolveCycleDay(base, days); got != 3 {
		t.Fatalf("第 3 个偏移日漏签应重新计为连续 3 天，实际 %d", got)
	}
}
