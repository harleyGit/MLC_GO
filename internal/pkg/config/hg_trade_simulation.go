package ConfigPackage

import (
	"fmt"
	"os"
	"regexp"

	"github.com/spf13/viper"
)

// HGTradeSimulationConfig 是启动期的模拟环境声明；启用前还须验证同库部署登记。
type HGTradeSimulationConfig struct {
	DeploymentID string // 一次性独占部署标识；空值保持普通实例。
	Environment  Env    // 已确认的进程阶段；验证数据库登记时须再次匹配。
	AcceptNew    bool   // 控制新开户、下单和付款；false 保留已承诺业务的恢复能力。
}

// Isolated 表示本进程已显式声明独立模式；数据层验证通过前不应注册任何模拟入口。
func (cfg HGTradeSimulationConfig) Isolated() bool { return cfg.DeploymentID != "" }

var hgTradeSimulationID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// HGLoadTradeSimulationConfig 校验模拟部署、匹配阶段与互斥渠道，常规配置默认为关闭。
func HGLoadTradeSimulationConfig() (HGTradeSimulationConfig, error) {
	deployment := os.Getenv("MLC_TRADE_SIMULATION_DEPLOYMENT")
	accept := os.Getenv("MLC_TRADE_SIMULATION_ACCEPT_NEW")
	if deployment == "" && (accept == "" || accept == "false") {
		return HGTradeSimulationConfig{}, nil
	}
	stage, id := os.Getenv("SERVER_ENV"), os.Getenv("MLC_TRADE_SIMULATION_ID")
	if deployment != "isolated" || !hgIsSupportedEnv(Env(stage)) || viper.GetString(hgLoadedEnvKey) != stage ||
		!hgTradeSimulationID.MatchString(id) || (accept != "" && accept != "true" && accept != "false") {
		return HGTradeSimulationConfig{}, fmt.Errorf("模拟交易要求明确的独立部署、匹配环境及有效部署标识")
	}
	if IsCommerceDebugTradingEnabled() || IsMallCNYSandboxEnabled() || IsWalletDebugPaymentEnabled() {
		return HGTradeSimulationConfig{}, fmt.Errorf("虚拟卡部署与既有模拟收款通道互斥")
	}
	return HGTradeSimulationConfig{DeploymentID: id, Environment: Env(stage), AcceptNew: accept == "true"}, nil
}
