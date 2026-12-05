package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestHGMemberCartAndPaidEntitlement 使用本机随机测试身份，不触碰真实支付或 M 币。
func TestHGMemberCartAndPaidEntitlement(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 97)
	t.Setenv("MLC_COMMERCE_DEBUG_TRADING", "true")
	keyBytes := []byte("local-integration-only-payment-channel")
	t.Setenv("MLC_COMMERCE_SIMULATED_WEBHOOK_KEY", string(keyBytes))
	buyer, seller := util.GenerateBusinessID("CMTBUY"), util.GenerateBusinessID("CMTSELL")
	shop, key := util.GenerateBusinessID("CMTSHOP"), util.GenerateBusinessID("CMTKEY")
	image := "https://example.invalid/" + key + ".png"
	var product, plan, order string
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		write := func(query string, args ...any) {
			if _, err := db.ExecContext(clean, query, args...); err != nil {
				t.Errorf("清理本次会员验收行失败：%v", err)
			}
		}
		if order != "" {
			write(q.HGCommerceFixtureRemoveGrantSQL, order, buyer)
			write(q.HGCommerceFixtureRemoveMemberOrderSQL, order)
			write(q.HGCommerceFixtureRemoveSimEventSQL, order)
			write(q.HGCommerceFixtureRemoveSimRefundSQL, order, buyer, "SIMREF_"+order)
			write(q.HGCommerceFixtureRemoveSimPaymentSQL, order, buyer)
			write(q.HGCommerceFixtureRemoveReservationSQL, order)
			write(q.HGCommerceFixtureRemoveItemSQL, order, buyer)
			write(q.HGCommerceFixtureRemoveOrderSQL, order, buyer)
			write(q.HGCommerceFixtureRemoveTradeSQL, order, buyer)
		}
		if product == "" {
			_ = db.QueryRowContext(clean, q.HGCommerceFixtureFindDraftSQL, shop, key).Scan(&product)
		}
		if product != "" {
			write(q.HGCommerceFixtureRemoveCartSQL, buyer, product)
			write(q.HGCommerceFixtureRemoveProjectionSQL, product)
			write(q.HGCommerceFixtureRemoveOfferSQL, product)
			write(q.HGCommerceFixtureRemoveStockByProductSQL, product)
			write(q.HGCommerceFixtureRemoveIdentitySQL, product)
			write(q.HGCommerceFixtureRemoveSKUSQL, product)
			write(q.HGCommerceFixtureRemoveVersionSQL, product)
			write(q.HGCommerceFixtureRemovePublishKeySQL, shop, key)
			write(q.HGCommerceFixtureRemoveProductSQL, product)
		}
		if plan != "" {
			write(q.HGCommerceFixtureRemovePlanSQL, shop, plan)
		}
		write(q.HGCommerceFixtureRemoveMerchantSQL, shop)
		write(q.HGCommerceFixtureRemoveUserSQL, buyer)
		write(q.HGCommerceFixtureRemoveMediaSQL, seller, image)
	})
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureUserSQL, buyer, buyer, "not-a-login-hash", "test-only-salt"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureMerchantSQL, shop, seller, "模拟会员卡验收"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureMediaSQL, seller, image, "test-only"); err != nil {
		t.Fatal(err)
	}
	mall := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	snapshot, err := mall.HGSavePlan(ctx, seller, HGMemberPlan{Name: "普通店铺会员", Level: "standard", DurationDays: 30, DiscountBPS: 9500, DiscountCapCent: 1000})
	if err != nil {
		t.Fatal(err)
	}
	plan = snapshot.ID
	plans, err := mall.HGPlans(ctx, seller)
	if err != nil || len(plans) != 1 || plans[0].ID != plan {
		t.Fatalf("读回会员卡方案失败：%+v %v", plans, err)
	}
	draft, err := mall.HGCreateDraft(ctx, seller, key, HGDraftInput{
		CategoryID: "MLC-MEMBER-CARD", ProductType: HGMembershipCard, TemplateVersion: 1, Title: "模拟会员测试卡", ImageURLs: []string{image},
		Attributes: []HGAttributeValue{{AttributeID: "benefits", Values: []string{"测试 95 折"}}},
		SKUs:       []HGSKUInput{{PriceCent: 1990, InitialStock: 10, MembershipPlanID: plan, MembershipPlanVersion: 1, SpecPairs: []HGSpecPair{{AttributeID: "membership_level", ValueID: "standard"}, {AttributeID: "duration", ValueID: "d30"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	product = draft.ProductID
	sku := draft.SKUs[0].SKUID
	if err = mall.HGSubmit(ctx, seller, product, draft.Version); err != nil {
		t.Fatal(err)
	}
	if err = mall.HGReview(ctx, buyer, product, true, "", draft.Version+1); err != nil {
		t.Fatal(err)
	}
	if err = mall.HGSetSale(ctx, seller, product, draft.Version+2, true); err != nil {
		t.Fatal(err)
	}
	if err = mall.HGSetCart(ctx, buyer, HGCartRequest{ProductID: product, SKUID: sku, Quantity: 1, KeepExisting: true}); err != nil {
		t.Fatal(err)
	}
	cart, err := mall.HGCart(ctx, buyer)
	if err != nil || len(cart) != 1 || !cart[0].Available || cart[0].ProductType != HGMembershipCard {
		t.Fatalf("购物车没有持久化会员 SKU：%+v %v", cart, err)
	}
	store := HGNewOrderStore(db)
	request := HGReserveRequest{ProductID: product, SKUID: sku, Membership: true, Quantity: 1, ExpectedCent: 1990, RequestID: key}
	quote, err := store.HGPreview(ctx, buyer, request)
	if err != nil || quote.TotalCent != 1990 || quote.MembershipPlan == nil || quote.MembershipPlan.DurationDays != 30 {
		t.Fatalf("权益试算失败：%+v %v", quote, err)
	}
	record, err := store.HGReserve(ctx, buyer, request)
	if err != nil || record.Status != 1 || record.AddressID != "" {
		t.Fatalf("数字权益订单不应要求物流：%+v %v", record, err)
	}
	order = record.OrderID
	cart, err = mall.HGCart(ctx, buyer)
	if err != nil || len(cart) != 0 {
		t.Fatalf("本订单对应购物车项未清理：%+v %v", cart, err)
	}
	payment, err := store.HGStartSimulatedPayment(ctx, buyer, order)
	if err != nil {
		t.Fatal(err)
	}
	event := HGSimulatedEvent{EventID: util.GenerateBusinessID("CMTEVT"), PaymentID: payment.PaymentID, OrderID: order, ExternalPaymentID: util.GenerateBusinessID("CMTPAY"), Currency: "CNY", AmountCent: 1990, Status: "SUCCESS"}
	raw, _ := json.Marshal(event)
	for i := 0; i < 2; i++ {
		if _, err = store.HGApplySimulatedEvent(ctx, keyBytes, raw, HGSimulatedSignature(keyBytes, raw)); err != nil {
			t.Fatal(err)
		}
	}
	grants, err := store.HGMemberships(ctx, buyer)
	if err != nil || len(grants) != 1 || grants[0].Revoked || grants[0].DiscountBPS != 9500 || grants[0].EndsAt.Sub(grants[0].StartsAt) != 30*24*time.Hour {
		t.Fatalf("同次已验签回调未能幂等开通权益：%+v %v", grants, err)
	}
	discountQuote := HGOrderQuote{MerchantID: shop, TotalCent: 1990}
	if err = hgApplyMembershipDiscount(ctx, db, buyer, &discountQuote, false); err != nil || discountQuote.TotalCent != 1891 || discountQuote.MembershipDiscountCent != 99 {
		t.Fatalf("权益比例整数分试算错误：%+v %v", discountQuote, err)
	}
	if err = store.HGShipSimulated(ctx, seller, HGShipRequest{OrderID: order, Carrier: "测试", TrackingNumber: "TEST"}); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("数字权益订单不可物流发货：%v", err)
	}
	if err = store.HGRefundSimulated(ctx, buyer, order); err != nil {
		t.Fatal(err)
	}
	grants, err = store.HGMemberships(ctx, buyer)
	if err != nil || len(grants) != 1 || !grants[0].Revoked {
		t.Fatalf("模拟退款未撤销本人会员权益：%+v %v", grants, err)
	}
}
