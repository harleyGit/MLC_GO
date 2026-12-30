package model

import (
	"errors"
	"time"
)

const (
	MembershipNormal = "normal"
	MembershipVIP    = "vip"
	MembershipSVIP   = "svip"
)

var (
	HGErrSVIPActiveBuyVIP     = errors.New("超级会员有效期内暂不能直接购买 VIP")
	HGErrPlanUnavailable      = errors.New("会员套餐已停售或未上架")
	HGErrQuoteConflict        = errors.New("会员购买状态已变化，请重新获取报价")
	HGErrUpgradePendingPolicy = errors.New("VIP 升级 SVIP 的差价和退款规则待确认")
)

// HGPlan 是数据库中的一个在售平台会员套餐，金额固定为整数人民币分。
type HGPlan struct {
	Code        string // 套餐稳定编码，如 VIP_30D。
	Type        string // vip 或 svip。
	DurationDay int64  // 单次购买延长天数。
	PriceCent   int64  // 标准整数人民币分。
	Version     uint64 // 当前套餐参数版本。
	Enabled     bool   // 是否接受新报价。
	Sort        uint16 // 展示排序。
}

// HGSubscription 是用户在数据库中的当前付费状态。是否生效必须用当前时刻判断。
type HGSubscription struct {
	UserID      string    // 用户业务标识。
	Type        string    // 数据库保存的档位 normal、vip 或 svip。
	Status      string    // 数据库保存的 normal、active 或 expired。
	EffectiveAt time.Time // 当前付费周期起点 UTC。
	ExpireAt    time.Time // 累计到期时间 UTC（不含）。
	PaidCent    int64     // 最近一次档位实付人民币分，用于升级剩余价值折算。
	PaidDays    int64     // 最近一次档位购买天数，用于升级剩余价值折算。
	Version     uint64    // 订阅快照版本。
}

// HGSubscriptionLedger 是一条已提交的付费会员变更历史。
type HGSubscriptionLedger struct {
	ID          uint64    // 流水序号游标。
	OrderID     string    // 来源订单。
	ChangeType  string    // ACTIVATE、RENEW、UPGRADE 或 REVOKE。
	Type        string    // 本次对应档位 vip 或 svip。
	Days        int64     // 增减天数，撤销为负。
	AmountCent  int64     // 实付或冲正整数人民币分。
	EffectiveAt time.Time // 变更后生效时间 UTC。
	ExpireAt    time.Time // 变更后到期时间 UTC。
	Version     uint64    // 变更后的订阅快照版本。
	CreatedAt   time.Time // 流水创建 UTC 时间。
}

// HGIsMembershipActive 是付费会员生效的唯一判定函数：状态为 active 且 effectiveAt <= now < expireAt。
func HGIsMembershipActive(status string, effectiveAt, expireAt, now time.Time) bool {
	return status == "active" && !now.Before(effectiveAt) && now.Before(expireAt)
}

// HGEffectiveType 返回按当前时刻计算的实际可用付费档位，过期时立即归一为 normal。
func (s HGSubscription) HGEffectiveType(now time.Time) string {
	if !HGIsMembershipActive(s.Status, s.EffectiveAt, s.ExpireAt, now) {
		return MembershipNormal
	}
	return s.Type
}

// HGPriceQuote 是按服务端规则计算的购买类型与报价，不接受客户端折扣或差价。
type HGPriceQuote struct {
	Kind       string // NEW、RENEW 或 UPGRADE。
	PlanCode   string // 套餐编码。
	PlanVer    uint64 // 套餐参数版本。
	Type       string // vip 或 svip。
	Days       int64  // 购买天数。
	ListCent   int64  // 套餐标准整数分。
	CreditCent int64  // 升级抵扣的剩余 VIP 价值，整数分。
	PayCent    int64  // 本单应付整数人民币分，始终 >= 1。
}

// HGQuoteMembership 根据当前有效档位计算开通或续费报价。跨档报价需要已确认的差价及退款规则。
func HGQuoteMembership(sub HGSubscription, plan HGPlan, now time.Time) (HGPriceQuote, error) {
	quote := HGPriceQuote{Kind: "NEW", PlanCode: plan.Code, PlanVer: plan.Version, Type: plan.Type,
		Days: plan.DurationDay, ListCent: plan.PriceCent, PayCent: plan.PriceCent}
	if plan.Code == "" || !plan.Enabled || plan.DurationDay <= 0 || plan.PriceCent <= 0 ||
		(plan.Type != MembershipVIP && plan.Type != MembershipSVIP) {
		return quote, HGErrPlanUnavailable
	}
	current := sub.HGEffectiveType(now)
	if current == MembershipNormal {
		return quote, nil
	}
	if current == MembershipSVIP && plan.Type == MembershipVIP {
		return quote, HGErrSVIPActiveBuyVIP
	}
	if current == plan.Type {
		quote.Kind = "RENEW"
		return quote, nil
	}
	return quote, HGErrUpgradePendingPolicy
}
