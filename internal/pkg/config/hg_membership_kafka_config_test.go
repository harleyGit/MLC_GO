package ConfigPackage

import (
	"testing"

	"github.com/spf13/viper"
)

func hgSetMembershipKafkaConfig(t *testing.T, env string, membershipFlag bool, consumerEnabled bool) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("SERVER_ENV", env)
	if membershipFlag {
		t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
	} else {
		t.Setenv("MLC_MEMBERSHIP_ENABLED", "false")
	}
	viper.Set(hgLoadedEnvKey, env)
	viper.Set("kafka.business.brokers", []string{"127.0.0.1:19092"})
	viper.Set("kafka.business.acks", "all")
	viper.Set("kafka.business.topics", []string{"mlc.domain.events"})
	for _, name := range []string{"feed", "search", "statistic", "audit", "interaction", "danmaku"} {
		viper.Set("kafka.business.consumers."+name+".group_id", "mlc-go-test-"+name)
	}
	viper.Set("kafka.business.consumers.membership_growth.enabled", consumerEnabled)
	viper.Set("kafka.business.consumers.membership_growth.group_id", "mlc-go-debug-membership-growth")
}

func TestHGMembershipGrowthKafkaRequiresDebugFlagAndExplicitConsumerEnable(t *testing.T) {
	cases := []struct {
		name     string
		env      string
		flag     bool
		consumer bool
		want     bool
	}{
		{"debug with both flags", "debug", true, true, true},
		{"debug without membership module", "debug", false, true, false},
		{"debug without explicit consumer enable", "debug", true, false, false},
		{"pre never registers", "pre", true, true, false},
		{"prod never registers", "prod", true, true, false},
		{"loaded env mismatch never registers", "pre", true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hgSetMembershipKafkaConfig(t, tc.env, tc.flag, tc.consumer)
			if tc.name == "loaded env mismatch never registers" {
				viper.Set(hgLoadedEnvKey, "pre")
			}
			cfg, _, err := GetKafkaConfig()
			if err != nil {
				t.Fatal(err)
			}
			group := cfg.Business.Consumers.MembershipGrowth
			if group.Enabled != tc.want {
				t.Fatalf("MembershipGrowth.Enabled = %v, want %v", group.Enabled, tc.want)
			}
			if group.GroupID != "mlc-go-debug-membership-growth" {
				t.Fatalf("MembershipGrowth.GroupID = %q", group.GroupID)
			}
		})
	}
}

func TestHGMembershipGrowthKafkaValidatesTopicAndGroupIsolation(t *testing.T) {
	t.Run("must use outbox primary topic", func(t *testing.T) {
		hgSetMembershipKafkaConfig(t, "debug", true, true)
		viper.Set("kafka.business.consumers.membership_growth.topics", []string{"mlc.some.other.topic"})
		if _, _, err := GetKafkaConfig(); err == nil {
			t.Fatal("会员成长消费组订阅非主 topic 应被拒绝")
		}
	})
	t.Run("group id cannot collide with other consumers", func(t *testing.T) {
		hgSetMembershipKafkaConfig(t, "debug", true, true)
		viper.Set("kafka.business.consumers.membership_growth.group_id", "mlc-go-test-feed")
		if _, _, err := GetKafkaConfig(); err == nil {
			t.Fatal("消费组 ID 复用应被拒绝")
		}
	})
}

func TestDebugKafkaYAMLKeepsMembershipGrowthDisabledByDefault(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("MLC_CONFIG_DIR", projectConfigDir(t))
	t.Setenv("SERVER_ENV", "debug")
	t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
	if err := LoadConfig("debug"); err != nil {
		t.Fatalf("LoadConfig(debug): %v", err)
	}
	cfg, _, err := GetKafkaConfig()
	if err != nil {
		t.Fatalf("GetKafkaConfig(): %v", err)
	}
	group := cfg.Business.Consumers.MembershipGrowth
	if group.Enabled || group.GroupID != "mlc-go-debug-membership-growth" {
		t.Fatalf("debug 默认配置必须保持会员成长消费关闭并预置独立 group_id: %+v", group)
	}
}
