package ConfigPackage

import (
	"testing"

	"github.com/spf13/viper"
)

func TestHGTradeSimulationIsolation(t *testing.T) {
	previous := viper.Get(hgLoadedEnvKey)
	t.Cleanup(func() { viper.Set(hgLoadedEnvKey, previous) })
	for _, tc := range []struct {
		name, stage, loaded, deployment, newOrders, legacy string
		enabled, accepting, invalid                        bool
	}{
		{"默认关闭", "debug", "debug", "", "", "", false, false, false},
		{"真实 prod 默认关闭", "prod", "prod", "", "", "", false, false, false},
		{"仅开写标志被拒", "prod", "prod", "", "true", "", false, false, true},
		{"隔离 debug", "debug", "debug", "isolated", "true", "", true, true, false},
		{"pre 拒绝模拟声明", "pre", "pre", "isolated", "true", "", false, false, true},
		{"prod 拒绝模拟声明", "prod", "prod", "isolated", "true", "", false, false, true},
		{"隔离维护期仍可读取存量", "debug", "debug", "isolated", "false", "", true, false, false},
		{"标签不匹配", "prod", "debug", "isolated", "true", "", false, false, true},
		{"不与旧模拟通道同进程", "debug", "debug", "isolated", "true", "true", false, false, true},
		{"未知环境", "local", "local", "isolated", "true", "", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SERVER_ENV", tc.stage)
			t.Setenv("MLC_TRADE_SIMULATION_DEPLOYMENT", tc.deployment)
			t.Setenv("MLC_TRADE_SIMULATION_ID", "trade-fixture-unique-stage")
			t.Setenv("MLC_TRADE_SIMULATION_ACCEPT_NEW", tc.newOrders)
			t.Setenv("MLC_COMMERCE_DEBUG_TRADING", tc.legacy)
			t.Setenv("MLC_MALL_CNY_SANDBOX", "")
			t.Setenv("MLC_WALLET_DEBUG_PAYMENT_ENABLED", "")
			viper.Set(hgLoadedEnvKey, tc.loaded)
			config, err := HGLoadTradeSimulationConfig()
			if (err != nil) != tc.invalid || config.Isolated() != tc.enabled || config.AcceptNew != tc.accepting {
				t.Fatalf("模拟配置不符：隔离=%t，允许新承诺=%t，错误=%v", config.Isolated(), config.AcceptNew, err)
			}
		})
	}
}
