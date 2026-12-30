package service

import (
	"context"
	"time"

	q "MLC_GO/internal/pkg/mysql/queries"
)

// HGMembershipOrderView 是会员订单的支付与虚拟履约双状态视图，对应设计 6.2 节展示矩阵。
type HGMembershipOrderView struct {
	OrderID           string    `json:"orderId"`             // 商城统一订单 ID，可跳转现有收银台。
	PlanCode          string    `json:"plan_code"`           // 成交套餐编码。
	PlanVersion       uint64    `json:"plan_version,string"` // 成交套餐版本。
	MembershipType    string    `json:"membership_type"`     // vip 或 svip。
	DurationDays      int64     `json:"duration_days"`       // 购买天数。
	AmountCent        int64     `json:"amount_cent,string"`  // 应付/实付整数人民币分。
	QuoteKind         string    `json:"quote_kind"`          // NEW、RENEW 或 UPGRADE。
	PaymentStatus     string    `json:"payment_status"`      // pending、paid、closed 或 refunded。
	FulfillmentStatus string    `json:"fulfillment_status"`  // pending、processing、completed、failed 或 revoked。
	UpdatedAt         time.Time `json:"updated_at"`          // 权威快照更新时间 UTC。
}

// HGOrdersPage 返回本人会员订单及支付、履约状态。游标为上一页最后一个 order_id。
func (s *HGSubscriptionService) HGOrdersPage(ctx context.Context, userID, cursor string) ([]HGMembershipOrderView, string, error) {
	query := q.HGMembershipUserOrderPageSQL
	args := []any{userID}
	if cursor != "" {
		query += q.HGMembershipUserOrderBeforeSQL
		args = append(args, cursor)
	}
	rows, err := s.db.QueryContext(ctx, query+q.HGMembershipUserOrderPageOrderSQL, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	views := make([]HGMembershipOrderView, 0, 20)
	for rows.Next() {
		var item HGMembershipOrderView
		var fulfillment string
		var paid uint8
		var orderState uint8
		if err := rows.Scan(&item.OrderID, &item.PlanCode, &item.PlanVersion, &item.MembershipType, &item.DurationDays,
			&item.AmountCent, &item.QuoteKind, &fulfillment, &paid, &orderState, &item.UpdatedAt); err != nil {
			return nil, "", err
		}
		item.UpdatedAt = item.UpdatedAt.UTC()
		item.PaymentStatus, item.FulfillmentStatus = hgMapOrderStates(paid, orderState, fulfillment)
		views = append(views, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(views) > 20 {
		views = views[:20]
		return views, views[len(views)-1].OrderID, nil
	}
	return views, "", nil
}

func hgMapOrderStates(paid, orderState uint8, fulfillment string) (string, string) {
	payment := "pending"
	switch {
	case paid == 2 && fulfillment == "REVOKED":
		payment = "refunded"
	case paid == 2:
		payment = "paid"
	case paid == 4 || orderState == 5:
		payment = "closed"
	}
	switch fulfillment {
	case "COMPLETED":
		return payment, "completed"
	case "REVOKED":
		return payment, "revoked"
	case "FAILED":
		return payment, "failed"
	case "CLOSED":
		if payment == "closed" || payment == "refunded" {
			return payment, "revoked"
		}
		return payment, "pending"
	default:
		if payment == "refunded" {
			return payment, "revoked"
		}
		if payment == "paid" {
			return payment, "processing"
		}
		return payment, "pending"
	}
}
