package model

import (
	"encoding/hex"
	"errors"
	"math"
	"testing"
	"time"

	"MLC_GO/internal/response/hgerrors"
)

func TestHGGrantKeyPolicy(t *testing.T) {
	const hgDay = "2026-12-31"
	for _, hgCase := range []struct {
		policy   string // 规则的业务去重策略。
		bySource bool   // 更换对象应生成新键。
		byDate   bool   // 更换业务日应生成新键。
	}{
		{"user_lifetime", false, false},
		{"user_date", false, true},
		{"source_id", true, false},
		{"source_date", true, true},
	} {
		t.Run(hgCase.policy, func(t *testing.T) {
			hgKey := func(hgUser, hgRule, hgSource, hgDate string) [32]byte {
				t.Helper()
				hgDigest, err := HGGrantKey(hgUser, hgRule, hgCase.policy, hgSource, hgDate)
				if err != nil {
					t.Fatal(err)
				}
				return hgDigest
			}
			hgBase := hgKey("u1", "video_like", "v1", hgDay)
			if (hgBase != hgKey("u1", "video_like", "v2", hgDay)) != hgCase.bySource ||
				(hgBase != hgKey("u1", "video_like", "v1", "2027-01-01")) != hgCase.byDate ||
				hgBase == hgKey("u2", "video_like", "v1", hgDay) || hgBase == hgKey("u1", "video_watch", "v1", hgDay) {
				t.Fatal("授权键的用户、规则或业务去重范围错误")
			}
			if hgCase.policy == "source_date" && hex.EncodeToString(hgBase[:]) != "73b3894c1346e66f9732c08d33ea12651828007a0c1c4e4ebfad9acc3ab186cd" {
				t.Fatalf("授权键编码变化：%x", hgBase)
			}
		})
	}
	for _, hgInput := range [][5]string{
		{"", "rule", "user_lifetime", "", ""}, {"u", "", "user_date", "", hgDay},
		{"u", "rule", "unknown", "", ""}, {"u", "rule", "source_id", "", ""},
		{"u", "rule", "user_date", "", "2026-02-29"}, {"u", "rule", "source_date", "v", ""},
	} {
		if _, err := HGGrantKey(hgInput[0], hgInput[1], hgInput[2], hgInput[3], hgInput[4]); !errors.Is(err, hgerrors.HGMembershipInvalidArgument) {
			t.Fatalf("未拒绝无效授权键：%v", hgInput)
		}
	}
}

func TestHGQualifiedPayloadReplay(t *testing.T) {
	hgTime := time.Date(2026, 12, 31, 16, 0, 0, 123456789, time.UTC)
	hgDigest := HGQualifiedPayloadDigest("u1", "order_completed", "ORDER", "o1", hgTime, math.MaxUint64)
	hgReplay := HGQualifiedPayloadDigest("u1", "order_completed", "ORDER", "o1", hgTime.In(time.FixedZone("CST", 8*3600)).Truncate(time.Millisecond), math.MaxUint64)
	if err := HGCheckReplay(hgDigest[:], hgReplay); err != nil {
		t.Fatalf("同一 UTC 毫秒的重放应匹配：%v", err)
	}
	hgChanged := HGQualifiedPayloadDigest("u1", "order_completed", "ORDER", "o1", hgTime, math.MaxUint64-1)
	if err := HGCheckReplay(hgDigest[:], hgChanged); !errors.Is(err, hgerrors.HGMembershipIdempotencyConflict) {
		t.Fatalf("同键交易金额变化未拒绝：%v", err)
	}
	for _, hgStored := range [][]byte{nil, hgDigest[:31]} {
		if err := HGCheckReplay(hgStored, hgReplay); !errors.Is(err, hgerrors.HGMembershipTemporarilyUnavailable) {
			t.Fatalf("缺失摘要不能认定重放成功：%v", err)
		}
	}
}
