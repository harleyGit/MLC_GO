// Package payment 定义商城收银台的渠道契约，账户、订单和原子入账仍归既有交易仓储。
package payment

import (
	"errors"
	"time"
)

const HGMLCCard = "MLC_BANK_CARD" // 新旧 MLC 银行卡共用的公开渠道码，与既有账本存储值分离。

var hgNames = map[string]string{
	HGMLCCard:    "MLC 银行卡",
	"ALIPAY":     "支付宝支付",
	"WECHAT_PAY": "微信支付",
	"UNIONPAY":   "银联支付",
	"BANK_CARD":  "其他银行卡",
}

// HGChannelConfig 只读取 debug 启动配置中的排序及开关，预留的机构参数不进入 API。
type HGChannelConfig struct {
	Code    string `mapstructure:"code"`    // 固定渠道码，未知值或重复项拒绝启动。
	Enabled bool   `mapstructure:"enabled"` // 仅已装配的本地卡允许启用。
}

// HGChannel 是 cashier 响应中的单个支付选项；不包含商户或凭据引用。
type HGChannel struct {
	Code           string `json:"code"`                     // 发起授权时回传的稳定标识。
	Name           string `json:"name"`                     // 用户可见的支付方式。
	Enabled        bool   `json:"enabled"`                  // 是否允许为该支付单发起授权。
	DisabledReason string `json:"disabledReason,omitempty"` // 不可用时的公开原因。
	Action         string `json:"action"`                   // PIN_REQUIRED 或 NONE，禁用渠道不接收凭证。
}

// HGRegistry 在 debug 服务启动时冻结，每次查询单独生成可见选项。
type HGRegistry struct {
	channels []HGChannelConfig // 已验证的渠道顺序及开关。
}

// HGNewRegistry 校验完整的渠道集合；缺少机构适配器时不能仅靠改开关启用。
func HGNewRegistry(channels []HGChannelConfig) (HGRegistry, error) {
	if len(channels) != len(hgNames) {
		return HGRegistry{}, errors.New("收银台支付渠道配置不完整")
	}
	seen := make(map[string]bool, len(channels))
	for _, channel := range channels {
		if hgNames[channel.Code] == "" || seen[channel.Code] || channel.Enabled && channel.Code != HGMLCCard {
			return HGRegistry{}, errors.New("支付渠道重复、未知或尚未接入")
		}
		seen[channel.Code] = true
	}
	return HGRegistry{channels: append([]HGChannelConfig(nil), channels...)}, nil
}

// HGAllowsCard 同时用于读侧和写侧；旧配置未声明渠道列表时保留既有银行卡能力。
func (r HGRegistry) HGAllowsCard() bool {
	if r.channels == nil {
		return true
	}
	for _, channel := range r.channels {
		if channel.Code == HGMLCCard {
			return channel.Enabled
		}
	}
	return false
}

// HGOptions 仅使用主库快照和当前服务开关；PIN、余额、卡归属仍由写入事务复核。
func (r HGRegistry) HGOptions(accept, ready bool, amount int64, currency string, now, expires time.Time) []HGChannel {
	options := r.HGAvailability(accept)
	if !ready || amount <= 0 || currency != "CNY" || now.IsZero() || !now.Before(expires) {
		for i := range options {
			if options[i].Enabled {
				options[i].Enabled, options[i].Action, options[i].DisabledReason = false, "NONE", "当前订单不可支付"
			}
		}
	}
	return options
}

// HGAvailability 返回运维可见的站点能力，不使用虚构订单探测，也不返回机构配置。
func (r HGRegistry) HGAvailability(accept bool) []HGChannel {
	channels := r.channels
	if channels == nil {
		channels = []HGChannelConfig{{Code: HGMLCCard, Enabled: true}}
	}
	options := make([]HGChannel, 0, len(channels))
	for _, cfg := range channels {
		option := HGChannel{Code: cfg.Code, Name: hgNames[cfg.Code], Action: "NONE"}
		switch {
		case cfg.Code != HGMLCCard:
			option.DisabledReason = "暂未开通"
		case !cfg.Enabled || !accept:
			option.DisabledReason = "暂时停止支付"
		default:
			option.Enabled, option.Action = true, "PIN_REQUIRED"
		}
		options = append(options, option)
	}
	return options
}
