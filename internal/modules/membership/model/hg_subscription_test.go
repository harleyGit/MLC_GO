package model

import (
	"errors"
	"testing"
	"time"
)

func TestHGMembershipExpiryAndTierQuote(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(30 * 24 * time.Hour)
	vip := HGPlan{Code: "VIP_30D", Type: MembershipVIP, DurationDay: 30, PriceCent: 1500, Version: 1, Enabled: true}
	svip := HGPlan{Code: "SVIP_30D", Type: MembershipSVIP, DurationDay: 30, PriceCent: 2500, Version: 1, Enabled: true}
	sub := HGSubscription{Type: MembershipVIP, Status: "active", EffectiveAt: start, ExpireAt: end}
	if sub.HGEffectiveType(start.Add(-time.Millisecond)) != MembershipNormal || sub.HGEffectiveType(start) != MembershipVIP || sub.HGEffectiveType(end) != MembershipNormal {
		t.Fatal("订阅生效区间应为左闭右开")
	}
	if quote, err := HGQuoteMembership(sub, vip, end.Add(-time.Millisecond)); err != nil || quote.Kind != "RENEW" || quote.PayCent != 1500 {
		t.Fatal("有效期内同档续期报价异常", quote, err)
	}
	if _, err := HGQuoteMembership(sub, svip, end.Add(-time.Millisecond)); !errors.Is(err, HGErrUpgradePendingPolicy) {
		t.Fatal("未确认跨档差价时应拒绝报价", err)
	}
	if quote, err := HGQuoteMembership(sub, svip, end); err != nil || quote.Kind != "NEW" || quote.PayCent != 2500 {
		t.Fatal("到期瞬间可用新档和标准价格", quote, err)
	}
	sub.Type = MembershipSVIP
	if _, err := HGQuoteMembership(sub, vip, start); !errors.Is(err, HGErrSVIPActiveBuyVIP) {
		t.Fatal("有效 SVIP 应拒绝直接购买 VIP", err)
	}
}
