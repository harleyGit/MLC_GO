package model

import (
	"testing"
	"time"
)

func TestHGMembershipRuleConfiguration(t *testing.T) {
	start := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	boundary := start.Add(time.Hour)
	oldRule := HGRuleConfig{HGRule: HGRule{Code: HGCheckInRule, Version: 1, Name: "签到", RewardEXP: 5, Period: "DAILY", Enabled: true},
		EffectiveAt: start, EndAt: boundary, EventType: "membership.checkin.requested", SourceType: "CHECKIN", Formula: "fixed", Dedup: "user_date", PolicyJSON: []byte(`{"scope":"platform"}`)}
	newRule := oldRule
	newRule.Version = 2
	newRule.EffectiveAt, newRule.EndAt = boundary, time.Time{}
	if err := HGValidateRuleConfigs([]HGRuleConfig{newRule, oldRule}); err != nil {
		t.Fatal("相邻区间应通过", err)
	}
	for _, hgModify := range []func(*HGRuleConfig){
		func(r *HGRuleConfig) { r.EffectiveAt = boundary.Add(-time.Millisecond) },
		func(r *HGRuleConfig) { r.SpendStepCent = 1 },
		func(r *HGRuleConfig) { r.EventType = "untrusted.event" },
		func(r *HGRuleConfig) { r.PolicyJSON = []byte(`[]`) },
	} {
		candidate := newRule
		hgModify(&candidate)
		if err := HGValidateRuleConfigs([]HGRuleConfig{oldRule, candidate}); err == nil {
			t.Fatalf("接受了非法成长版本：%+v", candidate)
		}
	}
}

func TestHGMembershipLevelConfiguration(t *testing.T) {
	thresholds := []uint64{0, 100, 500, 1500, 5000, 15000, 50000}
	levels := make([]HGLevel, len(thresholds))
	for i, exp := range thresholds {
		levels[i] = HGLevel{Version: 1, Level: uint8(i), Name: "等级", MinimumEXP: exp}
	}
	if err := HGValidateLevelConfig(levels); err != nil {
		t.Fatal(err)
	}
	levels[2].MinimumEXP = levels[1].MinimumEXP
	if err := HGValidateLevelConfig(levels); err == nil {
		t.Fatal("接受重复门槛")
	}
}

func TestHGMembershipConfigTransition(t *testing.T) {
	at := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	draft := HGConfigRelease{ID: "test-level", Kind: "level", Version: 3, Revision: 1, Status: "draft", Author: "maker", ScopeType: "global", EffectiveAt: at, Checksum: HGIdentityDigest("level", "v3")}
	approved := draft
	approved.Revision, approved.Status, approved.Approver, approved.ApprovalID = 3, "approved", "reviewer", 8
	published := approved
	published.Revision, published.Status, published.PublishedAt = 4, "published", at
	if err := HGValidateConfigTransition(approved, published); err != nil {
		t.Fatal(err)
	}
	disabled := published
	disabled.Revision, disabled.Status, disabled.DisabledAt = 5, "disabled", at.Add(time.Hour)
	if err := HGValidateConfigTransition(published, disabled); err != nil {
		t.Fatal(err)
	}
	disabled.Checksum = HGIdentityDigest("level", "edited")
	if err := HGValidateConfigTransition(published, disabled); err == nil {
		t.Fatal("停用时接受了已发布内容的修改")
	}
	draft.Revision = 3
	if err := HGValidateConfigTransition(draft, published); err == nil {
		t.Fatal("接受了跳过审批发布")
	}
}
