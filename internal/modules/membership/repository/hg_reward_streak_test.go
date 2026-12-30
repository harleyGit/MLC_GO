package repository

import (
	"database/sql"
	"testing"
	"time"
)

func TestHGResolveCycleDayFromPersistedFacts(t *testing.T) {
	day := func(value int64) sql.NullInt64 { return sql.NullInt64{Int64: value, Valid: true} }
	legacy := sql.NullInt64{}
	current, err := time.ParseInLocation(time.DateOnly, "2025-03-08", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	// 构造 current 前若干天的映射。
	daysBefore := func(values ...sql.NullInt64) map[string]sql.NullInt64 {
		result := map[string]sql.NullInt64{"2025-03-08": values[0]}
		for index := 1; index < len(values); index++ {
			result[current.AddDate(0, 0, -index).Format(time.DateOnly)] = values[index]
		}
		return result
	}
	cases := []struct {
		name   string // 用例场景。
		input  map[string]sql.NullInt64
		expect uint32
	}{
		{"首日", daysBefore(legacy), 1},
		{"连续第三天", daysBefore(legacy, day(2)), 3},
		{"昨日完成七天周期后今天重新第一天", daysBefore(legacy, day(7), day(6)), 1},
		{"漏签中断昨日链条", map[string]sql.NullInt64{"2025-03-08": legacy}, 1},
		{"漏签更早中断", daysBefore(legacy, legacy, legacy), 3},
		{"已有当天持久化位置优先", daysBefore(day(5), legacy), 5},
		{"历史数据兼容满七天周期后重置", daysBefore(legacy, day(7), legacy), 1},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := hgResolveCycleDay(current, item.input); got != item.expect {
				t.Fatalf("周期位置得到 %d，期望 %d", got, item.expect)
			}
		})
	}
}
