package commerce

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	"MLC_GO/internal/modules/trade"
	config "MLC_GO/internal/pkg/config"
	mysql "MLC_GO/internal/pkg/mysql"
	q "MLC_GO/internal/pkg/mysql/queries"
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

// TestHGPaymentDebugReadBaseline 限速测量本机无归属请求的主库点查；不访问真实用户、生成订单或执行扣款。
func TestHGPaymentDebugReadBaseline(t *testing.T) {
	if os.Getenv("MLC_PAYMENT_DEBUG_READ_BASELINE") != "1" {
		t.Skip("读基线需显式开启")
	}
	store, _ := hgPaymentDebugStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	owner := util.GenerateBusinessID("READBUYER")
	ids := make([]string, 10000)
	for i := range ids {
		ids[i] = util.GenerateBusinessID("READPAY")
	}
	// 固定四个执行者，每个每两毫秒至多一次请求；仅测服务查询，不包含浏览器或 JWT。
	hgSimMeasureCapacity(t, ctx, store.db, "收银台无归属查询", 4, len(ids), 2*time.Millisecond, 0, func(index int) error {
		_, err := store.hgSimCashier(ctx, owner, ids[index])
		if hgerrors.Resolve(err).Code != hgerrors.HGPaymentOrderNotFound {
			return hgerrors.New(hgerrors.HGCommonConflict)
		}
		return nil
	})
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

// TestHGPaymentDebugLedger 全部使用随机主体及自有商品，在同一回滚事务检查两件商品付款及分次退款。
// 不写已有账户，不读取用户数据，不提交 Outbox，不改动部署登记。真实密码验证由独立用例覆盖。
func TestHGPaymentDebugLedger(t *testing.T) {
	store, ctx := hgPaymentDebugStore(t)
	fixture := make([]byte, 32+16+32+32) // 地址密钥、盐、凭证占位和挑战分别独立生成。
	if _, err := rand.Read(fixture); err != nil {
		t.Fatal(err)
	}
	if err := store.HGConfigureSimAddressKey(hex.EncodeToString(fixture[:32])); err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(query string, args ...any) {
		t.Helper()
		check(hgExactlyOne(tx.ExecContext(ctx, query, args...)))
	}
	id := util.GenerateBusinessID
	buyer, seller, shop, category := id("TBUY"), id("TSELL"), id("TSHOP"), id("TCAT")
	product, sku, address := id("TPROD"), id("TSKU"), id("TADDR")
	for _, user := range []string{buyer, seller} {
		write(q.HGCommerceFixtureUserSQL, user, user, "fixture", "fixture")
	}
	write(q.HGCommerceFixtureMerchantSQL, shop, seller, "付款测试店铺")
	write(q.HGCommerceFixtureCategorySQL, category, "付款测试类目")
	write(q.HGCommerceFixtureProductSQL, product, shop, category)
	write(q.HGCommerceFixtureVersionSQL, product, "测试商品")
	write(q.HGCommerceFixtureSKUSQL, sku, product)
	write(q.HGCommerceFixtureStockSQL, product)
	write(q.HGCommerceOfferInsertSQL, product, "BLACK", 299950, nil, false)
	write(q.HGCommerceFixtureAddressSQL, address, buyer, "测试", "00000000000", "测试", "test", "test", "测试地址")
	quote, err := store.hgSimQuoteRead(ctx, tx, buyer, trade.HGSimQuoteInput{ProductID: product, SKUID: sku, AddressID: address, Quantity: 2}, false)
	check(err)
	raw, err := json.Marshal(quote.address)
	check(err)
	quoteID, order, pay := id("TQUOTE"), id("TORD"), id("TPAY")
	write(q.HGSimQuoteInsertSQL, quoteID, buyer, product, sku, address, store.hgSimPrivacyDigest("quote-address", raw),
		2, quote.productVersion, quote.PriceVersion, quote.Breakdown.Payable, quote.ServerNow.Add(time.Minute))
	cmd := hgSimCommand{actor: buyer, operation: "create_order", key: id("TREQ"), hash: hgSimHash(quoteID)}
	check(store.hgReserveSimOrder(ctx, tx, cmd, trade.HGSimCreateInput{QuoteID: quoteID, RequestID: cmd.key}, order, pay))
	if _, err := hgPaymentSummary(ctx, tx, seller, pay); hgerrors.Resolve(err).Code != hgerrors.HGPaymentOrderNotFound {
		t.Fatal("卖家不可访问买家收银台")
	}
	account, err := hgSimEnsureAccount(ctx, tx, hgSimAccountBuyer, buyer)
	check(err)
	source, err := hgSimEnsureAccount(ctx, tx, hgSimAccountIssuance, id("TSOURCE"))
	check(err)
	card := id("TCARD")
	write(q.HGSimCardInsertSQL, card, buyer, account, "0123", 1)
	_, err = hgSimPostTransfer(ctx, tx, hgSimTransfer{"INIT", buyer, source, account, 5000000})
	check(err)
	check(hgSimStorePIN(ctx, tx, buyer, fixture[32:48], fixture[48:80], false))
	target, err := hgSimReadPayment(ctx, tx, buyer, pay)
	check(err)
	actor := hgSimActor{user: buyer, session: id("TSESSION")}
	input := hgSimChallengeInput{PaymentID: pay, CardID: card, Channel: payment.HGMLCCard, AttemptID: id("TATT")}
	view := hgSimChallengeView{ID: hex.EncodeToString(fixture[80:]), ServerNow: target.now, ExpiresAt: target.now.Add(time.Minute)}
	check(hgSavePaymentChallenge(ctx, tx, actor, input, target, 1, &view))
	confirm := hgSimConfirmInput{Channel: input.Channel, PaymentID: pay, CardID: card, AttemptID: input.AttemptID, ChallengeID: view.ID}
	for range 100 {
		code, err := store.hgApplyCardPayment(ctx, tx, actor, confirm, order, hgSimPINProof{version: 1, match: true})
		check(err)
		if code != 200 {
			t.Fatal("同一尝试未返回首次结果", code)
		}
	}
	// 已扣款后仍须核对原请求。跨会话只允许查询本人订单，不能以原授权重放写命令。
	changed := confirm
	changed.Channel = ""
	if err := hgSimCheckAttempt(ctx, tx, actor, changed); hgerrors.Resolve(err).Code != hgerrors.HGPaymentIdempotencyConflict {
		t.Fatal("已完成的尝试允许删除渠道字段")
	}
	otherSession := hgSimActor{user: buyer, session: id("TSESSION")}
	if err := hgSimCheckAttempt(ctx, tx, otherSession, confirm); hgerrors.Resolve(err).Code != hgerrors.HGPaymentIdempotencyConflict {
		t.Fatal("已完成的尝试允许更换登录会话")
	}
	var lines, net, count int64
	check(tx.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, pay).Scan(&lines, &net))
	check(tx.QueryRowContext(ctx, q.HGSimFixtureCountOutboxSQL, "debug-read-check", order).Scan(&count))
	if lines != 2 || net != 0 || count != 2 {
		t.Fatalf("支付分录=%d 净额=%d 建单及支付事件=%d", lines, net, count)
	}
	for refunded := 0; refunded <= 2; refunded++ {
		summary, err := hgPaymentSummary(ctx, tx, buyer, pay)
		check(err)
		row, err := hgSimLockOrder(ctx, tx, buyer, order)
		check(err)
		current, _, err := hgSimReadCard(ctx, tx, buyer)
		check(err)
		var escrow, original string
		var balance, available, held, sold int64
		check(tx.QueryRowContext(ctx, q.HGSimPaymentLedgerAccountsSQL, order, buyer, pay, 599900).Scan(&escrow, &balance, &original))
		check(tx.QueryRowContext(ctx, q.HGCommerceFixtureStockReadSQL, product).Scan(&available, &held, &sold))
		remaining := int64(2 - refunded)
		if summary.AmountMinor != 599900 || summary.Channel != payment.HGMLCCard || summary.Status != trade.HGSimPaid ||
			summary.RefundedMinor != int64(refunded)*299950 || original != account || balance != remaining*299950 ||
			current.BalanceMinor != 5000000-balance || sold != remaining || held != 0 || available+sold != 10 ||
			row.FulfillmentStatus != trade.HGSimWaitPack {
			t.Fatal("支付、担保、库存、履约或退款快照不一致", refunded)
		}
		if _, err := hgSimRefundAmount(row, row.RemainingQuantity+1); err == nil {
			t.Fatal("超额退款未拒绝")
		}
		if refunded == 2 {
			break
		}
		// 构造审核通过的未发货售后，再调用实际退款入账逻辑；不触发外部任务。
		amount, err := hgSimRefundAmount(row, 1)
		check(err)
		saleID := id("TSALE")
		write(q.HGSimSaleCreateSQL, saleID, order, buyer, shop, 1, amount, "测试退款", false, trade.HGSimRequested, "")
		write(q.HGSimSaleHoldSQL, order)
		write(q.HGSimSaleReviewSQL, trade.HGSimRefundPending, "", "", row.ServerNow, saleID, 1, trade.HGSimRequested)
		check(store.hgSimSaleOrderChange(ctx, tx, row, saleID, trade.HGSimRefundPending, seller, saleID, "after_sale.approved"))
		row, err = hgSimLockOrder(ctx, tx, buyer, order)
		check(err)
		sale, err := hgSimScanSale(tx.QueryRowContext(ctx, q.HGSimSaleReadSQL, saleID))
		check(err)
		check(store.hgSimCommitRefund(ctx, tx, row, sale, escrow, original))
	}
	check(tx.Rollback())
	if _, err := store.hgSimPaymentView(ctx, buyer, pay); hgerrors.Resolve(err).Code != hgerrors.HGPaymentOrderNotFound {
		t.Fatal("回滚后仍可查询付款")
	}
}
