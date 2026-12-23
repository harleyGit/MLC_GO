package module

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	module "MLC_GO/internal/handler"
	"MLC_GO/internal/modules/commerce"
	"MLC_GO/internal/modules/trade"
	router "MLC_GO/internal/pkg/hg_router"
	mysql "MLC_GO/internal/pkg/mysql"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
)

type hgBrowserMaintenanceFixture struct {
	buyer     string // 本次真实开卡与付款的隔离买家。
	buyerJWT  string // 付款时签发的原会话，仅用于本次验收。
	sellerJWT string // 本店店主，具有售后审核权限，未开虚拟卡。
	opsJWT    string // 具备对账读取权限的隔离运营。
	payment   string // 切换前已经成功且曾丢失 HTTP 响应的支付单。
	shop      string // 已审核店铺 ID。
	product   string // 隔离实物商品 ID，初始库存十件。
	sku       string // 该商品的公开 SKU ID。
	address   string // 买家现有收货地址业务 ID。
	card      string // 付款用的本人虚拟卡 ID。
}

// hgExerciseSimMaintenanceHTTP 以生产 Commerce 装配器重新注册路由并重建连接池，让停新覆盖真实入口及异步续作。
func hgExerciseSimMaintenanceHTTP(t *testing.T, ctx context.Context, db *sql.DB, client *redis.Client, fixture hgBrowserMaintenanceFixture) {
	t.Helper()
	t.Setenv("MLC_COMMERCE_DEBUG_TRADING", "false")
	t.Setenv("MLC_MALL_CNY_SANDBOX", "false")
	t.Setenv("MLC_WALLET_DEBUG_PAYMENT_ENABLED", "false")
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "12")
	oldModules := module.GetRegisteredModules()
	t.Cleanup(func() {
		module.ClearModules()
		module.RegisterModule(oldModules...)
	})
	open := func(deployment, accept string) (*httptest.Server, *commerce.HGSimTradeStore, func()) {
		t.Helper()
		t.Setenv("MLC_TRADE_SIMULATION_DEPLOYMENT", deployment)
		t.Setenv("MLC_TRADE_SIMULATION_ACCEPT_NEW", accept)
		manager, err := mysql.NewSQLManager()
		if err != nil {
			t.Fatal("无法重建隔离 MySQL 连接池", err)
		}
		t.Cleanup(func() { _ = manager.Close() })
		module.ClearModules()
		formal, sim := HGRegisterModules(manager, hgredis.HGNewRedisServiceWithClient(client))
		modules := module.GetRegisteredModules()
		if formal != nil || (sim != nil) != (deployment == "isolated") || len(modules) != 1 {
			t.Fatal("装配的渠道与隔离声明不符")
		}
		server := httptest.NewServer(http.StripPrefix(router.HGCommerceBasePath, modules[0].Handler()))
		t.Cleanup(server.Close)
		return server, sim, func() { server.Close(); _ = manager.Close() }
	}

	paidOrder, err := hgBrowserPaidOrder(ctx, db, fixture.payment, fixture.buyer)
	if err != nil {
		t.Fatal(err)
	}
	var paidAttempt string
	if err := db.QueryRowContext(ctx, q.HGSimFixtureSuccessfulAttemptSQL, fixture.payment, fixture.buyer).Scan(&paidAttempt); err != nil {
		t.Fatal("缺少原成功付款尝试", err)
	}
	const ok hgerrors.Code = 200
	const unavailable = hgerrors.HGPaymentChannelUnavailable
	call := func(server *httptest.Server, method, path, token string, input any, code hgerrors.Code, output any) {
		t.Helper()
		hgMaintenanceRequest(t, ctx, server, method, path, token, input, code, output)
	}
	buyer := fixture.buyerJWT
	quoteInput := trade.HGSimQuoteInput{ProductID: fixture.product, SKUID: fixture.sku, AddressID: fixture.address, Quantity: 1}
	active, _, closeActive := open("isolated", "true")
	var quote trade.HGSimQuoteView
	call(active, http.MethodPost, "/quotes", buyer, quoteInput, ok, &quote)
	command := trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("SIMCANARY")}
	var pending trade.HGSimOrderView
	call(active, http.MethodPost, "/orders", buyer, command, ok, &pending)
	var reserveQuote trade.HGSimQuoteView
	call(active, http.MethodPost, "/quotes", buyer, quoteInput, ok, &reserveQuote)
	challengeInput := map[string]string{"paymentId": pending.PaymentID, "cardId": fixture.card}
	var challenge struct {
		ID string `json:"challengeId"` // 切换前为未付订单签发的原挑战。
	}
	call(active, http.MethodPost, "/payments/challenges", buyer, challengeInput, ok, &challenge)
	if pending.Status != trade.HGSimPendingPayment || challenge.ID == "" || reserveQuote.ID == "" {
		t.Fatal("缺少切换前已建立的有效报价、未付单或挑战")
	}
	closeActive()

	maintenance, sim, closeMaintenance := open("isolated", "false")
	var capabilities struct {
		Simulation bool `json:"simulation"` // 已登记的模拟服务仍在线。
		AcceptNew  bool `json:"acceptNew"`  // 停新后的新承诺门禁。
	}
	call(maintenance, http.MethodGet, "/capabilities", buyer, nil, ok, &capabilities)
	if !capabilities.Simulation || capabilities.AcceptNew {
		t.Fatal("停新必须保留模拟能力，同时拒绝新承诺")
	}
	call(maintenance, http.MethodPost, "/bank/card/activate", fixture.sellerJWT, struct{}{}, unavailable, nil)
	call(maintenance, http.MethodPost, "/quotes", buyer, quoteInput, unavailable, nil)
	call(maintenance, http.MethodPost, "/orders", buyer,
		trade.HGSimCreateInput{QuoteID: reserveQuote.ID, RequestID: util.GenerateBusinessID("SIMBLOCK")}, unavailable, nil)
	call(maintenance, http.MethodPost, "/payments/challenges", buyer, challengeInput, unavailable, nil)
	attempt := util.GenerateBusinessID("SIMBLOCKPAY")
	call(maintenance, http.MethodPost, "/payments/confirm", buyer, map[string]string{
		"paymentId": pending.PaymentID, "cardId": fixture.card, "challengeId": challenge.ID, "attemptId": attempt, "pin": "314159",
	}, unavailable, nil)
	call(maintenance, http.MethodGet, "/payments/attempts?paymentId="+pending.PaymentID+"&attemptId="+attempt, buyer, nil, hgerrors.HGCommonNotFound, nil)

	var replay trade.HGSimOrderView
	call(maintenance, http.MethodPost, "/orders", buyer, command, ok, &replay)
	if replay.OrderID != pending.OrderID || replay.PaymentID != pending.PaymentID {
		t.Fatal("停新后原建单请求未返回同一单据")
	}
	call(maintenance, http.MethodGet, "/payments/detail?paymentId="+fixture.payment, fixture.sellerJWT, nil, hgerrors.HGPaymentOrderNotFound, nil)
	call(maintenance, http.MethodGet, "/orders/logistics?orderId="+paidOrder, fixture.sellerJWT, nil, hgerrors.HGMallOrderNotFound, nil)
	var payment struct {
		PaymentID string `json:"paymentId"` // 已扣款且可重新查证的支付单 ID。
		Status    string `json:"status"`    // 权威支付单或原尝试状态。
	}
	call(maintenance, http.MethodGet, "/payments/detail?paymentId="+fixture.payment, buyer, nil, ok, &payment)
	if payment.PaymentID != fixture.payment || payment.Status != "PAID" {
		t.Fatal("停新丢失原支付权威结果")
	}
	call(maintenance, http.MethodGet, "/payments/attempts?paymentId="+fixture.payment+"&attemptId="+paidAttempt, buyer, nil, ok, &payment)
	if payment.PaymentID != fixture.payment || payment.Status != "SUCCEEDED" {
		t.Fatal("停新丢失原成功尝试")
	}
	call(maintenance, http.MethodPost, "/orders/cancel", buyer, map[string]string{"orderId": pending.OrderID}, ok, &replay)
	if replay.Status != trade.HGSimClosed {
		t.Fatal("停新后未付订单应可关闭释放库存")
	}
	var current trade.HGSimOrderView
	call(maintenance, http.MethodGet, "/orders/detail?orderId="+paidOrder, buyer, nil, ok, &current)
	if current.AfterSaleID == "" || current.AfterSaleStatus != trade.HGSimRequested {
		t.Fatal("停新后无法读取已受理的待审售后")
	}
	salePath := "/orders/after-sales/detail?afterSaleId=" + current.AfterSaleID
	var sale struct {
		Version string `json:"version"`  // 售后审核使用的当前权威版本。
		Status  string `json:"status"`   // 已申请、已核准或退款完成等。
		Refund  string `json:"refundId"` // 退款到账后才分配的原路退款单。
	}
	call(maintenance, http.MethodGet, salePath, buyer, nil, ok, &sale)
	review := map[string]string{"shopId": fixture.shop, "afterSaleId": current.AfterSaleID, "version": sale.Version,
		"requestId": util.GenerateBusinessID("SIMCANARYREFUND"), "decision": "approve"}
	call(maintenance, http.MethodPost, "/merchant/after-sales/review", fixture.sellerJWT, review, ok, nil)
	refunds := commerce.HGStartSimRefundWorker(sim)
	defer refunds.Close()
	reconciliation := commerce.HGStartSimReconcileWorker(sim, false)
	defer reconciliation.Close()
	call(maintenance, http.MethodGet, "/ops/reconcile/cases", fixture.opsJWT, nil, ok, nil)

	deadline, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		call(maintenance, http.MethodGet, salePath, buyer, nil, ok, &sale)
		var metrics bytes.Buffer
		sim.HGWriteSimReconcileMetrics(&metrics)
		if sale.Status == "REFUNDED" && sale.Refund != "" &&
			!bytes.Contains(metrics.Bytes(), []byte("mlc_sim_reconcile_pages_total{scope=\"ORDER\"} 0\n")) {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("停新后退款或对账未完成：", sale.Status)
		case <-ticker.C:
		}
	}
	var card commerce.HGSimCardView
	call(maintenance, http.MethodGet, "/bank/card", buyer, nil, ok, &card)
	if card.BalanceMinor != 5000000 {
		t.Fatalf("停新退款未退回原卡：%d 分", card.BalanceMinor)
	}
	var status, lines int
	var amount, ledger, net, available, reserved, sold int64
	if err := db.QueryRowContext(ctx, q.HGSimFixtureRefundLedgerSQL, sale.Refund).Scan(&status, &amount, &ledger, &lines, &net); err != nil ||
		status != 2 || amount != 599900 || ledger != amount || lines != 2 || net != 0 {
		t.Fatalf("退款与账本不符：%d %d %d %d %d %v", status, amount, ledger, lines, net, err)
	}
	if err := db.QueryRowContext(ctx, q.HGCommerceFixtureStockReadSQL, fixture.product).Scan(&available, &reserved, &sold); err != nil ||
		available != 10 || reserved != 0 || sold != 0 {
		t.Fatalf("关单与退款后库存不符：%d/%d/%d %v", available, reserved, sold, err)
	}
	reconciliation.Close()
	refunds.Close()
	closeMaintenance()

	ordinary, _, closeOrdinary := open("", "false")
	call(ordinary, http.MethodGet, "/capabilities", buyer, nil, hgerrors.HGCommonNotFound, nil)
	closeOrdinary()
	resumed, _, closeResumed := open("isolated", "true")
	defer closeResumed()
	call(resumed, http.MethodPost, "/quotes", buyer, quoteInput, ok, &quote)
	call(resumed, http.MethodGet, salePath, buyer, nil, ok, &sale)
	if sale.Status != "REFUNDED" {
		t.Fatal("恢复后原退款未保持终态")
	}
	t.Log("生产 Commerce 装配：停新拒绝新增，原付款和尝试保留，关单退款库存 10/0/0，原卡 5000000 分，对账仍推进；普通实例无模拟路由，恢复后保留原退款。")
}

// hgMaintenanceRequest 检查语义 HTTP 和业务码；日志仅记录端点及状态，避免输出账户数据和凭证。
func hgMaintenanceRequest(t *testing.T, ctx context.Context, server *httptest.Server, method, path, token string,
	input any, expected hgerrors.Code, output any) {
	t.Helper()
	var body []byte
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := hgSignedSimBrowserRequest(ctx, server.URL, method, "/simulation"+path, token, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal("隔离维护 HTTP 请求失败", err)
	}
	defer resp.Body.Close()
	status := http.StatusOK
	if expected != 200 {
		status = expected.Definition().HTTPStatus
	}
	var envelope struct {
		Code hgerrors.Code   `json:"code"` // v2 的稳定成功或错误码。
		Data json.RawMessage `json:"data"` // 测试仅按各接口提取所需字段。
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&envelope); err != nil ||
		resp.StatusCode != status || envelope.Code != expected {
		t.Fatalf("%s 结果不符：HTTP %d，code %d；预期 %d/%d；%v", req.URL.Path, resp.StatusCode, envelope.Code, status, expected, err)
	}
	if output != nil {
		if err := json.Unmarshal(envelope.Data, output); err != nil {
			t.Fatalf("%s 响应字段解析失败：%v", req.URL.Path, err)
		}
	}
}
