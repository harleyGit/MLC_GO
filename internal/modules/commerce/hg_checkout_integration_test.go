package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
)

// hgFixtureGateway 不访问任何渠道；仅模拟受信适配器返回的收款、关闭和退款事实。
type hgFixtureGateway struct{}

func (hgFixtureGateway) HGStart(context.Context, HGFormalCharge) (string, error) {
	return "https://checkout.example.invalid/pay", nil
}

func hgFixtureProof(charge HGFormalCharge, status, external string) HGFormalProof {
	return HGFormalProof{Status: status, PaymentID: charge.PaymentID, ExternalID: external, Channel: charge.Channel,
		MerchantID: charge.MerchantID, Currency: charge.Currency, AmountCent: charge.AmountCent, PaidAt: time.Now().UTC().Truncate(time.Millisecond)}
}

func (hgFixtureGateway) HGCheck(_ context.Context, charge HGFormalCharge, close bool) (HGFormalProof, error) {
	if close {
		return hgFixtureProof(charge, "CLOSED", ""), nil
	}
	return hgFixtureProof(charge, "PAID", "PROOF-"+charge.PaymentID), nil
}

func (hgFixtureGateway) HGRefund(_ context.Context, charge HGFormalCharge, refundID, _ string) (HGFormalProof, error) {
	proof := hgFixtureProof(charge, "REFUNDED", "PROOF-"+refundID)
	proof.RefundID = refundID
	return proof, nil
}

func TestHGFormalCheckoutMySQL(t *testing.T) {
	for _, hgChannel := range []string{HGFormalChannelAlipay, HGFormalChannelWeChat} {
		t.Run(hgChannel, func(t *testing.T) { hgCheckFormalGatewayMySQL(t, hgChannel) })
	}
}

// hgCheckFormalGatewayMySQL 使用相同用例验证两种正式渠道契约，所有外部事实来自测试适配器。
func hgCheckFormalGatewayMySQL(t *testing.T, hgChannel string) {
	db, ctx := hgCommerceLocalDB(t, 98)
	// 先验证并连接本机 debug 数据库，再在测试进程内切换纯逻辑闸门；不加载 pre 凭据、不启 HTTP/Kafka。
	before := viper.GetString("runtime.loaded_env")
	t.Cleanup(func() { viper.Set("runtime.loaded_env", before) })
	t.Setenv("SERVER_ENV", "pre")
	viper.Set("runtime.loaded_env", "pre")
	s, err := HGNewFormalCheckout(db, "fixture-not-dispatched", HGFormalCheckoutConfig{
		Gateway: hgFixtureGateway{}, Channel: hgChannel, MerchantID: "fixture-channel", RedirectHost: "checkout.example.invalid",
		CoinsPerCent: 2, CoinCapBPS: 1000,
	})
	if err != nil || s == nil {
		t.Fatalf("正式结算测试装配失败：%v", err)
	}
	product, category, shop := util.GenerateBusinessID("FGPROD"), util.GenerateBusinessID("FGCAT"), util.GenerateBusinessID("FGSHOP")
	seller, sku := util.GenerateBusinessID("FGSELL"), util.GenerateBusinessID("FGSKU")
	users := []string{util.GenerateBusinessID("FGBUY"), util.GenerateBusinessID("FGBUY"), util.GenerateBusinessID("FGBUY")}
	addresses := []string{util.GenerateBusinessID("FGADDR"), util.GenerateBusinessID("FGADDR"), util.GenerateBusinessID("FGADDR")}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		write := func(query string, values ...any) {
			if _, err := db.ExecContext(clean, query, values...); err != nil {
				t.Errorf("清理正式结算夹具失败：%v", err)
			}
		}
		for i, user := range users {
			rows, err := db.QueryContext(clean, q.HGCommerceFixtureOrderIDsSQL, user)
			if err != nil {
				t.Errorf("读取夹具订单失败：%v", err)
				continue
			}
			var ids []string
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					t.Error(err)
					break
				}
				ids = append(ids, id)
			}
			_ = rows.Close()
			for _, id := range ids {
				write(q.HGCommerceFixtureRemoveCheckoutSQL, id, user)
				write(q.HGCommerceFixtureRemoveLiveRefundSQL, id, user)
				write(q.HGCommerceFixtureRemoveLivePaymentSQL, id, user)
				write(q.HGCommerceFixtureRemoveReservationSQL, id)
				write(q.HGCommerceFixtureRemoveItemSQL, id, user)
				write(q.HGCommerceFixtureRemoveOrderSQL, id, user)
				write(q.HGCommerceFixtureRemoveTradeSQL, id, user)
			}
			write(q.HGCommerceFixtureRemoveAddressSQL, addresses[i], user)
			write(q.HGCommerceFixtureRemoveUserSQL, user)
		}
		write(q.HGCommerceFixtureRemoveGroupsSQL, product)
		write(q.HGCommerceFixtureRemoveStockSQL, product)
		write(q.HGCommerceFixtureRemoveSKUSQL, product)
		write(q.HGCommerceFixtureRemoveVersionSQL, product)
		write(q.HGCommerceFixtureRemoveProductSQL, product)
		write(q.HGCommerceFixtureRemoveCategorySQL, category)
		write(q.HGCommerceFixtureRemoveMerchantSQL, shop)
	})
	write := func(target interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	}, query string, values ...any) {
		t.Helper()
		if _, err := target.ExecContext(ctx, query, values...); err != nil {
			t.Fatal(err)
		}
	}
	write(db, q.HGCommerceFixtureMerchantSQL, shop, seller, "正式结算隔离店铺")
	write(db, q.HGCommerceFixtureCategorySQL, category, "正式结算隔离类目")
	write(db, q.HGCommerceFixtureProductSQL, product, shop, category)
	write(db, q.HGCommerceFixtureVersionSQL, product, "正式结算夹具")
	write(db, q.HGCommerceFixtureSKUSQL, sku, product)
	write(db, q.HGCommerceFixtureStockSQL, product)
	write(db, q.HGCommerceFixtureGroupOfferSQL, product, sku)
	for i, user := range users {
		write(db, q.HGCommerceFixtureUserSQL, user, user, "fixture-not-a-password", "fixture-only")
		write(db, q.HGCommerceFixtureAddressSQL, addresses[i], user, "夹具收货人", "00000000000", "隔离测试", "test", "test", "不存在的测试地址")
	}
	request := func(i int, kind, group string, cents int64) HGFormalOrderRequest {
		return HGFormalOrderRequest{HGReserveRequest: HGReserveRequest{
			ProductID: product, SKUID: sku, AddressID: addresses[i], Quantity: 1, ExpectedCent: cents, RequestID: util.GenerateBusinessID("FGREQ"),
		}, PurchaseType: kind, GroupID: group}
	}
	pay := func(user string, order HGFormalOrderStatus, expected uint8) HGFormalOrderStatus {
		t.Helper()
		if _, err := s.HGStart(ctx, user, order.OrderID); err != nil {
			t.Fatal(err)
		}
		result, err := s.HGRefresh(ctx, user, order.OrderID)
		if err != nil || result.Status != expected {
			t.Fatalf("收款确认状态=%d，期望=%d：%v", result.Status, expected, err)
		}
		return result
	}
	open := request(0, "group_create", "", 80)
	first, err := s.HGCreateOrder(ctx, users[0], open)
	if err != nil || first.Group == nil || first.Group.Paid != 0 {
		t.Fatalf("未付款开团：%+v %v", first, err)
	}
	again, err := s.HGCreateOrder(ctx, users[0], open)
	if err != nil || again.OrderID != first.OrderID || again.Group.Held != 1 {
		t.Fatalf("开团重放不应重复占位：%+v %v", again, err)
	}
	if _, err := s.HGStart(ctx, users[1], first.OrderID); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("其他买家不得支付或读取订单：%v", err)
	}
	if _, err = s.HGStart(ctx, users[0], first.OrderID); err != nil {
		t.Fatal(err)
	}
	original, err := hgReadFormalRow(ctx, db, first.OrderID, users[0], false)
	if err != nil {
		t.Fatal(err)
	}
	if original.charge.Channel != hgChannel {
		t.Fatal("订单没有冻结部署指定的正式渠道")
	}
	hgWrong := hgFixtureProof(original.charge, "PAID", "WRONG-CHANNEL")
	hgWrong.Channel = HGFormalChannelWeChat
	if hgChannel == HGFormalChannelWeChat {
		hgWrong.Channel = HGFormalChannelAlipay
	}
	if err = s.hgApplyCharge(ctx, users[0], first.OrderID, hgWrong, false); err == nil {
		t.Fatal("另一渠道的收款凭证不得推进原订单")
	}
	bad := hgFixtureProof(original.charge, "PAID", "NOT-A-MATCHING-PROOF")
	bad.AmountCent++
	if err = s.hgApplyCharge(ctx, users[0], first.OrderID, bad, false); err == nil {
		t.Fatal("不匹配的渠道金额不得计入成团")
	}
	first = pay(users[0], first, hgCheckoutGroupPaid)
	if err := s.store.HGShip(ctx, seller, HGShipRequest{OrderID: first.OrderID, Carrier: "夹具", TrackingNumber: "FIXTURE"}); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("未成团不得发货：%v", err)
	}
	groups, err := s.HGGroups(ctx, product, sku)
	if err != nil || len(groups) != 1 || groups[0].ID != first.Group.ID {
		t.Fatalf("开团后应允许查询：%+v %v", groups, err)
	}
	var joined [2]HGFormalOrderStatus
	var joinErrs [2]error
	var wg sync.WaitGroup
	for i := range joined {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			joined[i], joinErrs[i] = s.HGCreateOrder(ctx, users[i+1], request(i+1, "group_join", first.Group.ID, 80))
		}(i)
	}
	wg.Wait()
	joinedIndex := -1
	for i := range joined {
		if joinErrs[i] == nil {
			if joinedIndex >= 0 {
				t.Fatal("最后一个名额不能被两人同时占用")
			}
			joinedIndex = i
		}
	}
	if joinedIndex < 0 {
		t.Fatalf("最后一个名额无人成功：%v", joinErrs)
	}
	winner, second := users[joinedIndex+1], joined[joinedIndex]
	pay(winner, second, hgCheckoutPaid)
	formed, err := s.HGStatus(ctx, users[0], first.OrderID)
	if err != nil || formed.Status != hgCheckoutPaid || formed.Group.Paid != 2 {
		t.Fatalf("成团需同时推进所有订单：%+v %v", formed, err)
	}
	if _, err := s.HGRefresh(ctx, winner, second.OrderID); err != nil {
		t.Fatal(err)
	}
	var available, reserved, sold int
	if err := db.QueryRowContext(ctx, q.HGCommerceFixtureStockReadSQL, product).Scan(&available, &reserved, &sold); err != nil || available != 8 || reserved != 0 || sold != 2 {
		t.Fatalf("成团库存应精确扣售两件：%d %d %d %v", available, reserved, sold, err)
	}
	if err = s.store.HGShip(ctx, seller, HGShipRequest{OrderID: first.OrderID, Carrier: "夹具", TrackingNumber: "FIXTURE"}); err != nil {
		t.Fatalf("本店应能发已确认成团的订单：%v", err)
	}
	refunded, err := s.HGRefund(ctx, winner, second.OrderID)
	if err != nil || refunded.Status != hgCheckoutRefunded {
		t.Fatalf("已付未发货退款失败：%+v %v", refunded, err)
	}
	if _, err = s.HGRefund(ctx, winner, second.OrderID); err != nil {
		t.Fatal(err)
	}
	late, err := s.HGCreateOrder(ctx, users[0], request(0, "group_create", "", 80))
	if err != nil {
		t.Fatal(err)
	}
	late = pay(users[0], late, hgCheckoutGroupPaid)
	write(db, q.HGCommerceFixtureExpireGroupSQL, late.Group.ID, product)
	expired, err := s.HGRefresh(ctx, users[0], late.OrderID)
	if err != nil || expired.Status != hgCheckoutRefunding {
		t.Fatalf("未成团应关闭履约并排退款：%+v %v", expired, err)
	}
	expired, err = s.HGRefresh(ctx, users[0], late.OrderID)
	if err != nil || expired.Status != hgCheckoutRefunded {
		t.Fatalf("未成团原路退款未确认：%+v %v", expired, err)
	}
	closed, err := s.HGCreateOrder(ctx, users[0], request(0, "single", "", 100))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.HGStart(ctx, users[0], closed.OrderID); err != nil {
		t.Fatal(err)
	}
	closed, err = s.HGCancel(ctx, users[0], closed.OrderID)
	if err != nil || closed.Status != hgCheckoutClosed {
		t.Fatalf("启动渠道后的取消需确认关闭：%+v %v", closed, err)
	}
	raceOrder, err := s.HGCreateOrder(ctx, users[0], request(0, "single", "", 100))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.HGStart(ctx, users[0], raceOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	write(db, q.HGCommerceCheckoutCloseSQL, raceOrder.OrderID)
	racing, err := hgReadFormalRow(ctx, db, raceOrder.OrderID, users[0], false)
	if err != nil {
		t.Fatal(err)
	}
	proof := hgFixtureProof(racing.charge, "PAID", "CLOSE-RACE-"+racing.charge.PaymentID)
	if err = s.hgApplyCharge(ctx, users[0], raceOrder.OrderID, proof, false); err != nil {
		t.Fatal(err)
	}
	pendingRefund, err := s.HGStatus(ctx, users[0], raceOrder.OrderID)
	if err != nil || pendingRefund.Status != hgCheckoutRefunding {
		t.Fatalf("关单竞态实际收款必须退款而不是恢复履约：%+v %v", pendingRefund, err)
	}
	settledRefund, err := s.HGRefresh(ctx, users[0], raceOrder.OrderID)
	if err != nil || settledRefund.Status != hgCheckoutRefunded {
		t.Fatalf("关单竞态原路退款未完成：%+v %v", settledRefund, err)
	}

	// 真正执行钱包 SQL，但所有余额、流水、lot 和 Outbox 都留在未提交事务内，不会投递真实 Kafka。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	user, order := users[0], util.GenerateBusinessID("FGCOIN")
	write(tx, q.HGSeedAccountAcceptanceSQL, user)
	req := request(0, "single", "", 98)
	req.RedeemCoins = 4
	reserve := hgFormalReservation{checkout: s, req: req}
	quote, discount, err := reserve.hgQuote(ctx, tx, user, true)
	if err != nil || discount != 2 || quote.TotalCent != 98 {
		t.Fatalf("授权钱包精确试算失败：%+v %d %v", quote, discount, err)
	}
	expiry := time.Now().UTC().Add(15 * time.Minute)
	hash := hgRequestHash(req.HGReserveRequest)
	write(tx, q.HGCommerceOrderCreateSQL, order, user, shop, product, "BLACK", sku, "钱包隔离夹具", []byte("{}"),
		1, 100, 98, req.RequestID, hash[:], addresses[0], "夹具", "00000000000", "夹具", expiry, 2, "")
	if err = reserve.hgWrite(ctx, tx, user, order, expiry, quote, discount); err != nil {
		t.Fatal(err)
	}
	row, err := hgReadFormalRow(ctx, tx, order, user, true)
	if err != nil || row.debitID == 0 || row.CoinCount != 4 {
		t.Fatalf("正式订单未关联真实扣币流水：%+v %v", row, err)
	}
	var balance int
	if err = tx.QueryRowContext(ctx, q.SelectCoinWalletSQL, user).Scan(&balance); err != nil || balance != 6 {
		t.Fatalf("钱包应扣四枚：%d %v", balance, err)
	}
	for range 2 {
		if err = s.hgReturnCoins(ctx, tx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.QueryRowContext(ctx, q.SelectCoinWalletSQL, user).Scan(&balance); err != nil || balance != 10 {
		t.Fatalf("重复退款不得多退币：%d %v", balance, err)
	}
}

func TestHGCommerceCombinedSKUFilterMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 98)
	category, shop := util.GenerateBusinessID("FSCAT"), util.GenerateBusinessID("FSSHOP")
	a, b := util.GenerateBusinessID("FSPROD"), util.GenerateBusinessID("FSPROD")
	matching := util.GenerateBusinessID("FSSKU")
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		remove := func(query, value string) {
			if _, err := db.ExecContext(clean, query, value); err != nil {
				t.Error(err)
			}
		}
		for _, product := range []string{a, b} {
			remove(q.HGCommerceFixtureRemoveOfferSQL, product)
			remove(q.HGCommerceFixtureRemoveSKUSQL, product)
			remove(q.HGCommerceFixtureRemoveVersionSQL, product)
			remove(q.HGCommerceFixtureRemoveProductSQL, product)
		}
		remove(q.HGCommerceFixtureRemoveTemplateSQL, category)
		remove(q.HGCommerceFixtureRemoveCategorySQL, category)
		remove(q.HGCommerceFixtureRemoveMerchantSQL, shop)
	})
	write := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	write(q.HGCommerceFixtureCategorySQL, category, "组合筛选隔离类目")
	write(q.HGCommerceFixtureMerchantSQL, shop, util.GenerateBusinessID("FSSELL"), "组合筛选隔离店铺")
	write(q.HGCommerceTemplateSaveSQL, category, HGPhysical, 1, `[
		{"attributeId":"color","name":"颜色","kind":"sale","inputType":"multi_select","filterable":true,"options":[{"id":"black","label":"黑"},{"id":"white","label":"白"}]},
		{"attributeId":"capacity","name":"容量","kind":"sale","inputType":"multi_select","filterable":true,"options":[{"id":"s","label":"128GB"},{"id":"l","label":"256GB"}]}]`, "fixture")
	write(q.HGCommerceTemplatePublishSQL, category, HGPhysical, 1)
	for _, product := range []string{a, b} {
		write(q.HGCommerceFixtureProductSQL, product, shop, category)
		write(q.HGCommerceFixtureVersionSQL, product, "组合筛选夹具")
	}
	sku := func(id, product, code, specs string) {
		write(q.HGCommerceFixtureSearchSKUSQL, id, product, code, specs, specs)
	}
	sku(matching, a, "BLACK-L", `[{"attributeId":"color","valueId":"black"},{"attributeId":"capacity","valueId":"l"}]`)
	sku(util.GenerateBusinessID("FSSKU"), b, "BLACK-S", `[{"attributeId":"color","valueId":"black"},{"attributeId":"capacity","valueId":"s"}]`)
	sku(util.GenerateBusinessID("FSSKU"), b, "WHITE-L", `[{"attributeId":"color","valueId":"white"},{"attributeId":"capacity","valueId":"l"}]`)
	s := HGNewService(HGNewRepository(db), nil)
	page, err := s.HGSearchProducts(ctx, category, HGPhysical, "", "color=black,capacity=l")
	if err != nil || len(page.List) != 1 || page.List[0].ProductID != a || page.List[0].MatchedSKUID != matching {
		t.Fatalf("同一 SKU 匹配失败或误收跨 SKU 商品：%+v %v", page, err)
	}
	page, err = s.HGSearchProducts(ctx, category, HGPhysical, "", "color=black|white,capacity=l")
	if err != nil || len(page.List) != 2 {
		t.Fatalf("同属性多值应为 OR：%+v %v", page, err)
	}
	write(q.HGCommerceFixtureDisableSkuOfferSQL, b, "WHITE-L")
	page, err = s.HGSearchProducts(ctx, category, HGPhysical, "", "color=black|white,capacity=l")
	if err != nil || len(page.List) != 1 || page.List[0].ProductID != a {
		t.Fatalf("已停售 SKU 不能作为匹配结果：%+v %v", page, err)
	}
	if _, err = s.HGSearchProducts(ctx, category, HGPhysical, "", "color=black,color=white"); !errors.Is(err, ErrHGAttributeInvalid) {
		t.Fatalf("重复维度未被拒绝：%v", err)
	}
}
