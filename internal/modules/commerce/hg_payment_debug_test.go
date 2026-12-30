package commerce

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	config "MLC_GO/internal/pkg/config"
	mysql "MLC_GO/internal/pkg/mysql"
	util "MLC_GO/internal/pkg/utils"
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

// hgPaymentDebugStore 仅装配显式指定的本机 debug 主库，测试不使用真实买家或订单。
func hgPaymentDebugStore(t *testing.T) (*HGSimTradeStore, context.Context) {
	t.Helper()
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
	t.Cleanup(func() { _ = manager.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	store, err := HGNewSimTradeStore(ctx, manager.HGSimulationDB(), "debug-read-check", cfg)
	if err != nil {
		t.Fatal(err)
	}
	return store, ctx
}

func TestHGPaymentDebugRead(t *testing.T) {
	store, ctx := hgPaymentDebugStore(t)
	now := time.Now().UTC()
	options := store.channels.HGOptions(store.acceptNew, true, 599900, "CNY", now, now.Add(time.Minute))
	if len(options) != 5 || options[0].Code != payment.HGMLCCard || !options[0].Enabled {
		t.Fatal("debug 渠道配置未生效")
	}
	_, err := store.hgSimCashier(ctx, "HG_NO_BUYER", "HG_NO_PAYMENT")
	if hgerrors.Resolve(err).Code != hgerrors.HGPaymentOrderNotFound {
		t.Fatal("无归属的收银台查询未按协议返回 404", hgerrors.Resolve(err).Code)
	}
}

// TestHGPaymentDebugAuthorization 使用随机业务 ID 在一个回滚事务内核验授权 SQL，不创建账户或扣款。
func TestHGPaymentDebugAuthorization(t *testing.T) {
	store, ctx := hgPaymentDebugStore(t)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	actor := hgSimActor{user: util.GenerateBusinessID("TBUY"), session: util.GenerateBusinessID("TSESSION")}
	input := hgSimChallengeInput{PaymentID: util.GenerateBusinessID("TPAY"), CardID: "TCARD", Channel: payment.HGMLCCard, AttemptID: "first"}
	now := time.Now().UTC()
	target := hgSimPaymentTarget{amount: 599900, currency: "CNY", orderVersion: 1, now: now}
	save := func(request hgSimChallengeInput, digit string) (string, error) {
		view := hgSimChallengeView{ID: strings.Repeat(digit, 64), ServerNow: time.Now().UTC(), ExpiresAt: now.Add(time.Minute)}
		err := hgSavePaymentChallenge(ctx, tx, actor, request, target, 1, &view)
		return view.ID, err
	}
	first, err := save(input, "a")
	if err != nil {
		t.Fatal(err)
	}
	if replay, err := save(input, "b"); err != nil || replay != first {
		t.Fatal("同一授权请求未返回原挑战", err)
	}
	changed := input
	changed.CardID = "OTHER"
	if _, err := save(changed, "c"); hgerrors.Resolve(err).Code != hgerrors.HGPaymentIdempotencyConflict {
		t.Fatal("同一请求变更卡标识应冲突")
	}
	changed = input
	changed.AttemptID = "second"
	if _, err := save(changed, "d"); err != nil {
		t.Fatal(err)
	}
	if _, err := save(input, "e"); hgerrors.Resolve(err).Code != hgerrors.HGPaymentChallengeInvalid {
		t.Fatal("重放旧授权不得复活已失效的挑战")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}

func TestHGPaymentChannelBinding(t *testing.T) {
	store := &HGSimTradeStore{acceptNew: true, pin: &hgSimPINSecurity{}}
	for _, code := range []string{"ALIPAY", "WECHAT_PAY", "UNIONPAY", "BANK_CARD", "unknown"} {
		_, err := store.hgCreateSimChallenge(context.Background(), hgSimActor{}, hgSimChallengeInput{Channel: code})
		if hgerrors.Resolve(err).Code != hgerrors.HGPaymentChannelUnavailable {
			t.Fatal("未接入渠道不得索取银行卡授权", code)
		}
		_, err = store.hgConfirmSimPayment(context.Background(), hgSimActor{}, hgSimConfirmInput{Channel: code})
		if hgerrors.Resolve(err).Code != hgerrors.HGPaymentChannelUnavailable {
			t.Fatal("未接入渠道不得扣银行卡余额", code)
		}
	}
	now := time.Now().UTC()
	target := hgSimPaymentTarget{amount: 1, currency: "CNY", now: now}
	actor := hgSimActor{session: "session"}
	challenge := hgSimChallenge{session: hgPaymentBinding(actor.session, payment.HGMLCCard, "first"),
		channel: payment.HGMLCCard, attempt: "first", card: "card", amount: 1, currency: "CNY", expires: now.Add(time.Minute)}
	if challenge.hgValidate(actor, "card", target, hgSimPINCredential{}) != nil {
		t.Fatal("有效渠道授权被拒绝")
	}
	challenge.attempt = "other"
	if challenge.hgValidate(actor, "card", target, hgSimPINCredential{}) == nil {
		t.Fatal("不允许替换尝试号")
	}
	challenge.channel = ""
	if challenge.hgValidate(actor, "card", target, hgSimPINCredential{}) == nil {
		t.Fatal("不允许删除渠道字段降级为旧授权")
	}
}
