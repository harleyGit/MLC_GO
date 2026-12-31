package repository

import (
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/model"
)

func TestHGMembershipLegacyConfigMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	levelRelease, err := repo.HGConfigRelease(ctx, "level", 1)
	if err != nil || levelRelease.Status != "legacy" || !levelRelease.EffectiveAt.IsZero() || levelRelease.Approver != "" {
		t.Fatalf("等级历史来源不一致：%+v %v", levelRelease, err)
	}
	levels, err := repo.HGConfigLevels(ctx, 1)
	if err != nil || len(levels) != 7 || levels[6].MinimumEXP != 50000 {
		t.Fatalf("等级版本读取失败：%+v %v", levels, err)
	}
	rules, err := repo.HGConfigRules(ctx, 1)
	if err != nil || len(rules) != 12 {
		t.Fatalf("成长规则历史读取失败：已读 %d 条，%v", len(rules), err)
	}
	trusted := 0
	for _, rule := range rules {
		if rule.HGHasTrustedSource() {
			trusted++
		}
	}
	if trusted != 4 || model.HGValidateRuleConfigs(rules) == nil {
		t.Fatalf("缺少权威生产者的种子不能作为待发布规则：已绑定 %d 条", trusted)
	}
	at := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	login, err := repo.HGRule(ctx, "daily_login", at)
	if err != nil || login.Enabled || login.Version != 1 {
		t.Fatalf("未接入的登录来源应保持停发：%+v %v", login, err)
	}
	checkin, err := repo.HGRule(ctx, model.HGCheckInRule, at)
	if err != nil || !checkin.Enabled || checkin.RewardEXP != 5 {
		t.Fatalf("已绑定签到配置不可读：%+v %v", checkin, err)
	}
}
