package commerce

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	config "MLC_GO/internal/pkg/config"
	mysql "MLC_GO/internal/pkg/mysql"
	"MLC_GO/internal/response/hgerrors"
)

func TestHGPaymentPrecision(t *testing.T) {
	view := hgSimPaymentView{AmountMinor: math.MaxInt64, Version: math.MaxUint64}
	raw, err := json.Marshal(view)
	var values map[string]any
	if err != nil || json.Unmarshal(raw, &values) != nil || values["amountMinor"] != "9223372036854775807" || values["version"] != "18446744073709551615" {
		t.Fatal("金额或版本未以十进制字符串无损传输")
	}
	if json.Unmarshal([]byte(`{"amountMinor":"9223372036854775808"}`), &view) == nil {
		t.Fatal("未拒绝溢出金额")
	}
}

// TestHGPaymentDebugRead 只在显式指定的本机 debug 实例核验装配、渠道配置和无归属的支付查询。
func TestHGPaymentDebugRead(t *testing.T) {
	if os.Getenv("MLC_PAYMENT_DEBUG_CHECK") != "1" || os.Getenv("SERVER_ENV") != "debug" || os.Getenv("MLC_CONFIG_DIR") == "" {
		t.Skip("需要显式指定本机 debug 配置和检查开关")
	}
	if config.HGInitBusinessRuntimeEnv() != nil || config.LoadConfig("debug") != nil {
		t.Fatal("debug 配置初始化失败")
	}
	dbConfig, err := config.GetMySQLConfig()
	if err != nil || dbConfig.Host != "127.0.0.1" {
		t.Fatal("只允许本机 MySQL")
	}
	cfg, err := config.HGLoadTradeSimulationConfig()
	if err != nil || !cfg.Isolated() {
		t.Fatal("当前 debug 未装配商城交易服务")
	}
	manager, err := mysql.NewSQLManager()
	if err != nil {
		t.Fatal("本机主库连接失败")
	}
	defer manager.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := HGNewSimTradeStore(ctx, manager.HGSimulationDB(), "debug-read-check", cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	options := store.channels.HGOptions(store.acceptNew, true, 599900, "CNY", now, now.Add(time.Minute))
	if len(options) != 5 || options[0].Code != payment.HGMLCCard || !options[0].Enabled {
		t.Fatal("debug 渠道配置未生效")
	}
	_, err = store.hgSimCashier(ctx, "HG_NO_BUYER", "HG_NO_PAYMENT")
	if hgerrors.Resolve(err).Code != hgerrors.HGPaymentOrderNotFound {
		t.Fatal("无归属的收银台查询未按协议返回 404", hgerrors.Resolve(err).Code)
	}
}
