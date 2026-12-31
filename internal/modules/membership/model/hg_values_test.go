package model

import (
	"math"
	"testing"
	"time"
)

func TestHGMembershipExperienceBounds(t *testing.T) {
	for _, hgCase := range []struct {
		current uint64 // 原余额，整数 EXP。
		delta   int64  // 入账或扣回的整数 EXP。
		want    uint64 // 期望余额。
		valid   bool   // 计算是否应成功。
	}{
		{0, 0, 0, true}, {1, -1, 0, true}, {0, -1, 0, false},
		{HGMaxExperience - 1, 1, HGMaxExperience, true}, {HGMaxExperience, 1, 0, false},
		{HGMaxExperience, math.MinInt64, 0, false}, {1, math.MaxInt64, 0, false},
		{math.MaxUint64, -1, 0, false},
	} {
		got, err := HGExperienceAfter(hgCase.current, hgCase.delta)
		if (err == nil) != hgCase.valid || got != hgCase.want {
			t.Fatalf("余额边界 %+v 得到 %d, %v", hgCase, got, err)
		}
	}
}

func TestHGMembershipTimeAndDigest(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2027, 1, 1, 0, 0, 0, 0, zone)
	before := HGPersistedTime(midnight.Add(-time.Nanosecond))
	if before.Location() != time.UTC || before.Format(time.RFC3339Nano) != "2026-12-31T15:59:59.999Z" ||
		before.In(zone).Format(time.DateOnly) != "2026-12-31" || HGPersistedTime(midnight).In(zone).Format(time.DateOnly) != "2027-01-01" {
		t.Fatal("UTC 毫秒或上海日期边界错误")
	}
	key := HGIdentityDigest("grant", "ab", "c")
	if key != HGIdentityDigest("grant", "ab", "c") || key == HGIdentityDigest("grant", "a", "bc") || key == HGIdentityDigest("reversal", "ab", "c") {
		t.Fatal("业务摘要未隔离字段边界或作用域")
	}
}
