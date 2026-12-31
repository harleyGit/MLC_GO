package dto

import (
	"crypto/sha256"
	"net/http"
	"time"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/response/hgerrors"
)

// HGQuoteRequest 是 POST /purchase/quote 的报价参数，用户和价格由服务端确定。
type HGQuoteRequest struct {
	PlanCode         string `json:"plan_code"`         // 必填，稳定套餐编码，最多 32 个 ASCII 字符。
	Action           string `json:"action"`            // 必填，purchase、renew 或 upgrade。
	AgreementVersion string `json:"agreement_version"` // 必填，确认的协议版本，最多 64 个 ASCII 字符。
}

// HGQuoteIdentity 绑定报价请求的套餐、动作及协议版本。用户标识取自认证上下文。
func (hgRequest HGQuoteRequest) HGQuoteIdentity(headers http.Header, userID string) (string, [sha256.Size]byte, error) {
	hgKey, err := HGIdempotencyKey(headers, "")
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	if len(hgRequest.PlanCode) > 32 || !hgPurchaseID.MatchString(hgRequest.PlanCode) || !hgAgreementID.MatchString(hgRequest.AgreementVersion) {
		return "", [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	switch hgRequest.Action {
	case "purchase", "renew", "upgrade":
	default:
		return "", [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	hgHash, err := model.HGRequestDigest(userID, "purchase.quote", hgRequest.PlanCode, hgRequest.Action, hgRequest.AgreementVersion)
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	return hgKey, hgHash, nil
}

// HGQuote 是会员报价快照，用于建单前确认金额、协议及授权区间。
type HGQuote struct {
	QuoteID                string     `json:"quote_id"`                 // 本人报价标识，建单时原样提交。
	PlanCode               string     `json:"plan_code"`                // 冻结的套餐编码。
	MembershipType         string     `json:"membership_type"`          // vip 或 svip。
	PriceCent              int64      `json:"price_cent,string"`        // 待支付整数分，以十进制字符串传输。
	Currency               string     `json:"currency"`                 // 结算币种 CNY。
	DurationDays           uint32     `json:"duration_days"`            // 套餐有效天数。
	PlanVersion            uint64     `json:"plan_version,string"`      // 报价绑定的套餐版本。
	PolicyVersion          uint64     `json:"policy_version,string"`    // 定价策略版本。
	QuoteExpiresAt         time.Time  `json:"quote_expires_at"`         // 报价失效时刻，UTC 毫秒。
	ExpectedEntitlementEnd *time.Time `json:"expected_entitlement_end"` // 预期到期时刻，UTC 毫秒，正常新购待履约时为 null。
}

// HGOrder 是 POST /purchase/orders 的成功载荷。异步受理时 HTTP 202 仍使用业务码 200。
type HGOrder struct {
	OrderID           string     `json:"order_id"`           // 商城订单 ID，创建中尚未绑定时为空。
	OrderNo           string     `json:"order_no"`           // 订单展示编号，尚未绑定时为空。
	PaymentIntentID   string     `json:"payment_intent_id"`  // 收银台引用，未生成时为空。
	ExpiresAt         *time.Time `json:"expires_at"`         // 支付截止时刻，UTC 毫秒，未生成时为 null。
	FulfillmentStatus string     `json:"fulfillment_status"` // 权威履约状态，待处理为 PENDING，执行中为 PROCESSING。
}
