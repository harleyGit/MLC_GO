package payment

import (
	"math"
	"testing"
	"time"
)

func TestHGChannelRegistry(t *testing.T) {
	config := []HGChannelConfig{{HGMLCCard, true}, {"ALIPAY", false}, {"WECHAT_PAY", false}, {"UNIONPAY", false}, {"BANK_CARD", false}}
	registry, err := HGNewRegistry(config)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, input := range []struct {
		accept, ready bool          // 是否允许新付款及订单是否待付。
		amount        int64         // 权威金额，分。
		currency      string        // 支付单币种。
		ttl           time.Duration // 剩余时间。
		want          bool          // 预期本地卡能力。
	}{
		{true, true, math.MaxInt64, "CNY", time.Minute, true},
		{false, true, 1, "CNY", time.Minute, false},
		{true, false, 1, "CNY", time.Minute, false},
		{true, true, -1, "CNY", time.Minute, false},
		{true, true, 0, "CNY", time.Minute, false},
		{true, true, 1, "USD", time.Minute, false},
		{true, true, 1, "CNY", 0, false},
	} {
		options := registry.HGOptions(input.accept, input.ready, input.amount, input.currency, now, now.Add(input.ttl))
		if len(options) != 5 || options[0].Enabled != input.want {
			t.Fatalf("渠道能力错误：%+v", options)
		}
		for _, option := range options[1:] {
			if option.Enabled || option.Action != "NONE" || option.DisabledReason == "" {
				t.Fatal("未开通的渠道不得发起支付")
			}
		}
	}
	for _, bad := range []HGChannelConfig{{"ALIPAY", true}, {"UNIONPAY", false}, {"UNKNOWN", false}} {
		config[1] = bad
		if _, err = HGNewRegistry(config); err == nil {
			t.Fatal("非法配置未拒绝", bad)
		}
	}
}
