package trade

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"MLC_GO/internal/response/hgerrors"
)

func TestHGSimAmount(t *testing.T) {
	for _, tc := range []struct {
		name     string
		unit     int64
		quantity uint32
		shipping int64
		discount int64
		currency string
		want     int64
	}{
		{"模拟人民币成交", 599900, 1, 0, 0, "CNY", 599900},
		{"运费与折扣", 999, 2, 500, 198, "CNY", 2300},
		{"乘法溢出", math.MaxInt64, 2, 0, 0, "CNY", 0},
		{"加法溢出", math.MaxInt64, 1, 1, 0, "CNY", 0},
		{"不接受币种替代", 100, 1, 0, 0, "MLC_COIN", 0},
		{"负价", -10, 1, 0, 0, "CNY", 0},
		{"负运费", 10, 1, -1, 0, "CNY", 0},
		{"负优惠", 10, 1, 0, -1, "CNY", 0},
		{"超额优惠", 10, 1, 0, 20, "CNY", 0},
		{"零应付", 10, 1, 0, 10, "CNY", 0},
		{"零件", 100, 0, 0, 0, "CNY", 0},
		{"超数量", 100, 11, 0, 0, "CNY", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			amount, err := HGSimAmount(tc.currency, tc.unit, tc.quantity, tc.shipping, tc.discount)
			if tc.want == 0 {
				if hgerrors.Resolve(err).Code != hgerrors.HGCommonInvalidParam {
					t.Fatalf("非法金额必须拒绝：%+v %v", amount, err)
				}
				return
			}
			if err != nil || amount.Payable != tc.want {
				t.Fatalf("应付分数=%d，期望 %d，错误=%v", amount.Payable, tc.want, err)
			}
		})
	}
}

func TestHGSimOrderWirePrecision(t *testing.T) {
	order := HGSimOrderView{
		OrderID:     "SIMORD_01JZ4M9T5P4P4CH7B4Y4QXAK8B",
		AmountMinor: math.MaxInt64,
		Version:     math.MaxUint64,
	}
	raw, err := json.Marshal(order)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"amountMinor":"9223372036854775807"`) ||
		!strings.Contains(string(raw), `"version":"18446744073709551615"`) {
		t.Fatalf("金额、版本必须以字符串传递：%s", raw)
	}
}

func TestHGSimTransitions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		machine  HGTradeMachine
		from, to HGTradeState
		want     bool
	}{
		{"订单确认付款", HGSimOrders, HGSimPendingPayment, HGSimPaid, true},
		{"订单付款后关闭", HGSimOrders, HGSimPaid, HGSimClosed, false},
		{"在途直接完成", HGSimOrders, HGSimShipping, HGSimCompleted, false},
		{"签收转完成", HGSimOrders, HGSimDelivered, HGSimCompleted, true},
		{"完成状态不会被退款覆盖", HGSimOrders, HGSimCompleted, HGSimClosed, false},
		{"支付到期关闭", HGSimPayments, HGSimReady, HGSimClosed, true},
		{"支付终态不能反转", HGSimPayments, HGSimClosed, HGSimPaid, false},
		{"未知尝试不是支付终态", HGSimPayments, HGSimReady, HGTradeState("UNKNOWN"), false},
		{"库存已售不可释放", HGSimReservations, HGSimCommitted, HGSimReleased, false},
		{"符合售后可以返库存", HGSimReservations, HGSimCommitted, HGSimReturned, true},
		{"预约不等于揽收", HGSimFulfillments, HGSimPacked, HGSimShipping, false},
		{"失败后允许重约", HGSimFulfillments, HGSimPickupFailed, HGSimPickupRequested, true},
		{"迟到轨迹不能回退", HGSimShipments, HGSimDelivered, HGSimInTransit, false},
		{"已审核售后启动退款", HGSimAfterSales, HGSimApproved, HGSimRefundPending, true},
		{"退款中可达可重试状态", HGSimAfterSales, HGSimRefundPending, HGSimFailedRetryable, true},
		{"结算不可跳过资格", HGSimSettlements, HGSimNotEligible, HGSimSettled, false},
		{"处理中结算成功", HGSimSettlements, HGSimSettling, HGSimSettled, true},
		{"重放不触发二次状态写", HGSimOrders, HGSimPaid, HGSimPaid, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HGSimCanTransition(tc.machine, tc.from, tc.to); got != tc.want {
				t.Fatalf("转换 %s → %s 结果=%t，期望 %t", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

func TestHGSimOwnerAndReceipt(t *testing.T) {
	for _, tc := range []struct {
		actor, owner string
		allowed      bool
	}{
		{"BUYER", "BUYER", true},
		{"OTHER", "BUYER", false},
		{"buyer", "BUYER", false},
		{"", "", false},
	} {
		err := HGSimRequireOwner(tc.actor, tc.owner)
		if (err == nil) != tc.allowed {
			t.Fatalf("归属校验结果不符：%v", err)
		}
		if err != nil && hgerrors.Resolve(err).Code != hgerrors.HGMallOrderNotFound {
			t.Fatal("跨主体和不存在须返回相同结果")
		}
	}
	for _, tc := range []struct {
		order, shipment HGTradeState
		saleBlocked     bool
		allowed         bool
	}{
		{HGSimDelivered, HGSimDelivered, false, true},
		{HGSimDelivered, HGSimDelivered, true, false},
		{HGSimShipping, HGSimOutForDelivery, false, false},
		{HGSimDelivered, HGSimCreated, false, false},
	} {
		if got := HGSimMayConfirmReceipt(tc.order, tc.shipment, tc.saleBlocked); got != tc.allowed {
			t.Fatalf("确认收货状态 %v：允许=%t", tc, got)
		}
	}
}
