package commerce

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	membermodel "MLC_GO/internal/modules/membership/model"
	membersvc "MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

// HGConfigureSimAddressKey 只在启动期装配订单地址保护，密钥与 PIN pepper、IAM 秘密分离。
func (s *HGSimTradeStore) HGConfigureSimAddressKey(keyHex string) error {
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return errors.New("隔离模拟交易要求独立的 32 字节地址保护密钥")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	s.addressBox, err = cipher.NewGCMWithRandomNonce(block)
	s.addressKey = key
	return err
}

type hgSimAddress struct {
	Name   string `json:"receiverName"`     // 已冻结的收件人姓名，仅授权详情解密。
	Phone  string `json:"receiverPhone"`    // 已冻结的收件电话。
	Region string `json:"region"`           // 已冻结的收件地区。
	Detail string `json:"detailAddress"`    // 已冻结的详细地址。
	Remark string `json:"remark,omitempty"` // 买家留下的有界配送备注，不进列表和通知。
}

type hgSimQuote struct {
	trade.HGSimQuoteView                           // 客户端可见的已核验报价。
	skuCode              string                    // 稳定库存键，在同商品跨内容修订保持不变。
	productVersion       uint64                    // 报价时内容版本，价格不变但属性变化时也重报。
	address              hgSimAddress              // 仅用于本次报价版本计算与成交快照。
	membership           *membermodel.HGPriceQuote // 平台会员卡快照；实物单为 nil。
}

func (s *HGSimTradeStore) hgSimPrivacyDigest(domain string, data []byte) []byte {
	mac := hmac.New(sha256.New, s.addressKey)
	_, _ = mac.Write([]byte(domain + "\x00"))
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

func (s *HGSimTradeStore) hgSimQuoteRead(ctx context.Context, db hgTemplateQuerier, buyer string, input trade.HGSimQuoteInput, lockAddress bool) (hgSimQuote, error) {
	var quote hgSimQuote
	var available, unit int64
	var specs []byte
	quote.HGSimQuoteInput, quote.Currency, quote.Simulation = input, trade.HGSimCurrency, true
	var planCode string
	var err error
	if input.AddressID == "" && s.membershipGrowth {
		err = db.QueryRowContext(ctx, q.HGSimMembershipQuoteCatalogSQL, input.SKUID, input.ProductID).Scan(
			&quote.ShopID, &quote.Title, &quote.skuCode, &specs, &unit, &available, &quote.productVersion, &quote.PriceVersion, &quote.ServerNow, &planCode)
	} else {
		err = db.QueryRowContext(ctx, q.HGSimQuoteCatalogSQL, input.SKUID, input.ProductID).Scan(
			&quote.ShopID, &quote.Title, &quote.skuCode, &specs, &unit, &available, &quote.productVersion, &quote.PriceVersion, &quote.ServerNow)
	}
	if errors.Is(err, sql.ErrNoRows) || err == nil && available < int64(input.Quantity) {
		return quote, hgerrors.New(hgerrors.HGMallStockInsufficient)
	}
	if err != nil {
		return quote, err
	}
	quote.Specs = specs
	if planCode != "" {
		if input.Quantity != 1 || input.AddressID != "" {
			return quote, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		svc := membersvc.HGNewSubscriptionService(s.db, "")
		price, err := svc.HGQuoteForSKU(ctx, db, buyer, input.SKUID, quote.ServerNow)
		if errors.Is(err, membermodel.HGErrSVIPActiveBuyVIP) || errors.Is(err, membermodel.HGErrUpgradePendingPolicy) {
			return quote, hgerrors.Wrap(hgerrors.HGCommonConflict, err)
		}
		if errors.Is(err, membermodel.HGErrPlanUnavailable) {
			return quote, hgerrors.New(hgerrors.HGMallQuoteChanged)
		}
		if err != nil {
			return quote, err
		}
		if price.PlanCode != planCode || price.ListCent != unit {
			return quote, hgerrors.New(hgerrors.HGMallQuoteChanged)
		}
		quote.membership = &price
		quote.PriceVersion = price.PlanVer
		quote.Breakdown, err = trade.HGSimAmount(trade.HGSimCurrency, price.ListCent, 1, 0, price.CreditCent)
	} else {
		quote.Breakdown, err = trade.HGSimAmount(trade.HGSimCurrency, unit, input.Quantity, 0, 0)
	}
	if err != nil {
		return quote, err
	}
	var owns int
	err = db.QueryRowContext(ctx, q.HGCommerceOrderBuyerMerchantSQL, quote.ShopID, buyer).Scan(&owns)
	if err == nil {
		return quote, hgerrors.New(hgerrors.HGCommonForbidden)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return quote, err
	}
	if quote.membership != nil {
		// 平台会员卡是单件虚拟商品，无地址、无物流；实物始终继续走本人地址校验。
		return quote, nil
	}
	addressSQL := q.HGSimOrderAddressSQL
	if lockAddress {
		addressSQL = q.HGSimOrderAddressLockSQL
	}
	err = db.QueryRowContext(ctx, addressSQL, input.AddressID, buyer, buyer).Scan(
		&quote.address.Name, &quote.address.Phone, &quote.address.Region, &quote.address.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return quote, err
}

// HGQuoteSimOrder 核对本人地址和实时价格，保存一次性报价；报价成功不预占库存。
func (s *HGSimTradeStore) HGQuoteSimOrder(ctx context.Context, buyer string, input trade.HGSimQuoteInput) (trade.HGSimQuoteView, error) {
	if !s.acceptNew || !s.channels.HGAllowsCard() || s.addressBox == nil {
		return trade.HGSimQuoteView{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	if buyer == "" || !hgID(input.ProductID) || !hgID(input.SKUID) || input.Quantity < 1 || input.Quantity > trade.HGSimMaxQuantity ||
		(input.AddressID == "" && (!s.membershipGrowth || input.Quantity != 1)) || (input.AddressID != "" && !hgID(input.AddressID)) {
		return trade.HGSimQuoteView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	quote, err := s.hgSimQuoteRead(ctx, s.db, buyer, input, false)
	if err != nil {
		return trade.HGSimQuoteView{}, err
	}
	quote.ID = util.GenerateBusinessID("SIMQUOTE")
	quote.ExpiresAt = quote.ServerNow.Add(5 * time.Minute)
	address, _ := json.Marshal(quote.address)
	// 平台会员报价冻结套餐版本、时长和升级口径，使用原有地址摘要字段保存服务端快照摘要。
	if quote.membership != nil {
		address, _ = json.Marshal(quote.membership)
	}
	_, err = s.db.ExecContext(ctx, q.HGSimQuoteInsertSQL, quote.ID, buyer, input.ProductID, input.SKUID, input.AddressID,
		s.hgSimPrivacyDigest("quote-address", address), input.Quantity, quote.productVersion, quote.PriceVersion, quote.Breakdown.Payable, quote.ExpiresAt)
	return quote.HGSimQuoteView, err
}

// HGCreateSimOrder 使用原请求幂等；同事务消费报价、预占库存、创建统一订单与唯一 READY 支付单。
func (s *HGSimTradeStore) HGCreateSimOrder(ctx context.Context, buyer string, input trade.HGSimCreateInput) (trade.HGSimOrderView, error) {
	if buyer == "" || !hgID(input.QuoteID) || !hgID(input.RequestID) || !hgText(input.Remark, 200, false) {
		return trade.HGSimOrderView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if s.addressBox == nil {
		return trade.HGSimOrderView{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	hash := hgSimHash(input.QuoteID, hex.EncodeToString(s.hgSimPrivacyDigest("quote-remark", []byte(input.Remark))))
	command := hgSimCommand{actor: buyer, operation: "create_order", key: input.RequestID, hash: hash}
	order, payment := util.GenerateBusinessID("SIMORD"), util.GenerateBusinessID("SIMPAY")
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		// 买家行先行串行化同主体请求，防止跨报价同键竞态或与物理删号交叉。
		var user string
		if err := tx.QueryRowContext(ctx, q.HGSimCardUserLockSQL, buyer, buyer).Scan(&user); err != nil {
			return err
		}
		existing, found, err := hgSimReplayCommand(ctx, tx, command)
		if err != nil || found {
			order = existing
			return err
		}
		if !s.acceptNew || !s.channels.HGAllowsCard() {
			return hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
		}
		return s.hgReserveSimOrder(ctx, tx, command, input, order, payment)
	})
	if err != nil {
		return trade.HGSimOrderView{}, err
	}
	return s.HGSimOrder(ctx, buyer, order)
}

func (s *HGSimTradeStore) hgReserveSimOrder(ctx context.Context, tx *sql.Tx, command hgSimCommand, input trade.HGSimCreateInput, order, payment string) error {
	var quoted trade.HGSimQuoteInput
	var addressRevision []byte
	var productVersion, priceVersion uint64
	var amount int64
	var expires time.Time
	err := tx.QueryRowContext(ctx, q.HGSimQuoteLockSQL, input.QuoteID, command.actor).Scan(&quoted.ProductID, &quoted.SKUID, &quoted.AddressID,
		&addressRevision, &quoted.Quantity, &productVersion, &priceVersion, &amount, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return hgerrors.New(hgerrors.HGCommonNotFound)
	}
	if err != nil {
		return err
	}
	var exists int
	err = tx.QueryRowContext(ctx, q.HGSimQuoteConsumedSQL, input.QuoteID).Scan(&exists)
	if err == nil {
		return hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var product uint64
	if err = tx.QueryRowContext(ctx, q.HGCommerceOrderProductLockSQL, quoted.ProductID).Scan(&product); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return hgerrors.New(hgerrors.HGMallPurchaseUnavailable)
		}
		return err
	}
	quote, err := s.hgSimQuoteRead(ctx, tx, command.actor, quoted, true)
	if err != nil {
		return err
	}
	if !expires.After(quote.ServerNow) {
		return hgerrors.New(hgerrors.HGMallQuoteExpired)
	}
	quote.ID = input.QuoteID
	address, _ := json.Marshal(quote.address)
	if quote.membership != nil {
		address, _ = json.Marshal(quote.membership)
	}
	if quote.productVersion != productVersion || quote.PriceVersion != priceVersion || quote.Breakdown.Payable != amount ||
		!hmac.Equal(addressRevision, s.hgSimPrivacyDigest("quote-address", address)) {
		return hgerrors.New(hgerrors.HGMallQuoteChanged)
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceStockReserveSQL, quoted.Quantity, quoted.Quantity, quoted.ProductID, quote.skuCode, quoted.Quantity)); err != nil {
		if errors.Is(err, ErrHGConflict) {
			return hgerrors.New(hgerrors.HGMallStockInsufficient)
		}
		return err
	}
	if quote.membership != nil && input.Remark != "" {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	quote.address.Remark = input.Remark
	address, _ = json.Marshal(quote.address)
	if quote.membership != nil {
		address = []byte(`{}`)
	}
	box := s.addressBox.Seal([]byte{1}, nil, address, []byte(order))
	if err = hgSimInsertOrder(ctx, tx, command, quote, order, payment, box); err != nil {
		return err
	}
	if err = hgSimSaveCommand(ctx, tx, command, order); err != nil {
		return err
	}
	return s.hgRecordChange(ctx, tx, hgSimChange{order: order, version: 1, action: "order.created", actor: command.actor, request: command.key, to: trade.HGSimPendingPayment})
}

func hgSimInsertOrder(ctx context.Context, tx *sql.Tx, command hgSimCommand, quote hgSimQuote, order, payment string, box []byte) error {
	expiry := quote.ServerNow.Add(15 * time.Minute)
	// 给复用事实表的用户级唯一键加域前缀，避免旧商城及钱包相同客户端请求 ID 冲突。
	keyHash := hgSimHash("virtual_card_order", command.key)
	key := "SIM_" + hex.EncodeToString(keyHash[:28])
	b := quote.Breakdown
	orderType := "PRODUCT"
	if quote.membership != nil {
		orderType = "MEMBERSHIP"
	}
	if _, err := tx.ExecContext(ctx, q.HGCommerceTradeCreateSQL, order, command.actor, key, hex.EncodeToString(command.hash[:]),
		orderType, quote.Title, b.Subtotal, b.Discount, b.Payable, expiry); err != nil {
		return err
	}
	itemID := util.GenerateBusinessID("COMITEM")
	if _, err := tx.ExecContext(ctx, q.HGCommerceTradeItemSQL, itemID, order, command.actor,
		quote.ProductID, quote.SKUID, quote.Title, quote.skuCode, quote.Quantity, b.Unit, b.Subtotal); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGCommerceOrderCreateSQL, order, command.actor, quote.ShopID, quote.ProductID, quote.skuCode, quote.SKUID, quote.Title,
		quote.Specs, quote.Quantity, b.Unit, b.Payable, key, command.hash[:], quote.AddressID, "", "", "", expiry, b.Discount, ""); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimSetModeSQL, order)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGCommerceReservationCreateSQL, util.GenerateBusinessID("COMRES"), order, quote.ProductID, quote.skuCode, quote.Quantity); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGSimPaymentInsertSQL, payment, order, command.actor, payment, hex.EncodeToString(command.hash[:]), b.Payable, expiry); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGSimOrderInsertSQL, order, quote.ID, payment, box); err != nil {
		return err
	}
	if quote.membership != nil {
		return membersvc.HGCreateFulfillmentTx(ctx, tx, command.actor, order, itemID, *quote.membership)
	}
	return nil
}

type hgSimOrderRow struct {
	trade.HGSimOrderView        // 仅对授权主体转为公开响应。
	id                   uint64 // commerce_order 内部游标，不按 JS Number 序列化。
	owner                string // 订单权威买家业务 ID。
	skuCode              string // 成交库存行的稳定编码。
	paymentStatus        uint8  // 统一 payment_order 当前状态。
	shipment             string // 当前有效模拟包裹 ID，未创建或已取消为空。
	refundBlocked        bool   // 售后冻结履约与确认收货的权威标志。
	refundedQuantity     uint32 // 已成功回补件数，不包括申请中数量。
}

func hgSimScanOrder(row interface{ Scan(...any) error }) (hgSimOrderRow, error) {
	var v hgSimOrderRow
	var specs []byte
	err := row.Scan(&v.id, &v.OrderID, &v.PaymentID, &v.owner, &v.ShopID, &v.ProductID, &v.SKUID, &v.skuCode, &v.Title,
		&specs, &v.Quantity, &v.AmountMinor, &v.Status, &v.paymentStatus, &v.Version, &v.CloseReason, &v.CreatedAt, &v.PayDeadline, &v.ServerNow,
		&v.FulfillmentStatus, &v.shipment, &v.refundBlocked, &v.SettlementStatus,
		&v.refundedQuantity, &v.RefundedMinor, &v.AfterSaleID, &v.AfterSaleStatus, &v.MembershipCard)
	if err == nil && (v.refundedQuantity > v.Quantity || v.RefundedMinor > v.AmountMinor) {
		return v, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	v.RemainingQuantity = v.Quantity - v.refundedQuantity
	v.Specs, v.Currency, v.Simulation = specs, trade.HGSimCurrency, true
	v.AllowedActions = []string{}
	switch v.paymentStatus {
	case 1:
		v.PaymentStatus = trade.HGSimReady
	case 2:
		v.PaymentStatus = trade.HGSimPaid
	case 4:
		v.PaymentStatus = trade.HGSimClosed
	}
	return v, err
}

// hgSimBuyerView 只接受同次主库查询的订单、支付和履约状态；命令仍在事务内重验。
func (s *HGSimTradeStore) hgSimBuyerView(row hgSimOrderRow) trade.HGSimOrderView {
	if row.Status == trade.HGSimPendingPayment && row.PaymentStatus == trade.HGSimReady {
		row.AllowedActions = append(row.AllowedActions, "cancel")
		if s.acceptNew && row.PayDeadline.After(row.ServerNow) {
			row.AllowedActions = append(row.AllowedActions, "pay")
		}
	}
	if row.shipment != "" && row.PaymentStatus == trade.HGSimPaid {
		row.AllowedActions = append(row.AllowedActions, "logistics")
	}
	if trade.HGSimMayConfirmReceipt(row.Status, row.FulfillmentStatus, row.refundBlocked) && row.shipment != "" {
		row.AllowedActions = append(row.AllowedActions, "confirmReceipt")
	}
	if row.PaymentStatus == trade.HGSimPaid && row.RemainingQuantity > 0 && !row.refundBlocked &&
		(!row.MembershipCard || row.AfterSaleID == "" || row.AfterSaleStatus == trade.HGSimRejected) {
		row.AllowedActions = append(row.AllowedActions, "requestAfterSale")
	}
	return row.HGSimOrderView
}

func hgSimOrderRowByID(ctx context.Context, db hgTemplateQuerier, id string) (hgSimOrderRow, error) {
	row, err := hgSimScanOrder(db.QueryRowContext(ctx, q.HGSimOrderDetailSQL, id))
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	return row, err
}

func hgSimLockOrder(ctx context.Context, tx *sql.Tx, buyer, id string) (hgSimOrderRow, error) {
	var owner string
	if err := tx.QueryRowContext(ctx, q.HGSimOrderLockSQL, id).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = hgerrors.New(hgerrors.HGMallOrderNotFound)
		}
		return hgSimOrderRow{}, err
	}
	if buyer != "" && buyer != owner {
		return hgSimOrderRow{}, hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	return hgSimOrderRowByID(ctx, tx, id)
}

// HGSimOrder 只读取当前买家的模拟订单事实及可执行动作。
func (s *HGSimTradeStore) HGSimOrder(ctx context.Context, buyer, id string) (trade.HGSimOrderView, error) {
	if buyer == "" || !hgID(id) {
		return trade.HGSimOrderView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	row, err := hgSimScanOrder(s.db.QueryRowContext(ctx, q.HGSimOwnerOrderSQL, id, buyer, buyer))
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	if err != nil {
		return trade.HGSimOrderView{}, err
	}
	if err = trade.HGSimRequireOwner(buyer, row.owner); err != nil {
		return trade.HGSimOrderView{}, err
	}
	return s.hgSimBuyerView(row), nil
}

type hgSimOrderPage struct {
	Items      []trade.HGSimOrderView `json:"items"`      // 本人最多 50 个模拟订单摘要。
	NextCursor string                 `json:"nextCursor"` // 下一页有界游标；空表示结束。
}

func (s *HGSimTradeStore) hgSimOrders(ctx context.Context, buyer, status, cursor, orderID string) (hgSimOrderPage, error) {
	page := hgSimOrderPage{Items: make([]trade.HGSimOrderView, 0, 50)}
	switch trade.HGTradeState(status) {
	case "", trade.HGSimPendingPayment, trade.HGSimPaid, trade.HGSimShipping, trade.HGSimDelivered, trade.HGSimCompleted, trade.HGSimClosed, trade.HGSimRefunded:
	default:
		return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if orderID != "" {
		if cursor != "" {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		order, err := s.HGSimOrder(ctx, buyer, orderID)
		if hgerrors.Resolve(err).Code == hgerrors.HGMallOrderNotFound {
			return page, nil
		}
		if err == nil && (status == "" || string(order.Status) == status) {
			page.Items = append(page.Items, order)
		}
		return page, err
	}
	scope := "buyer:" + buyer + ":" + status
	limit, err := s.hgSimCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimBuyerOrderPageSQL, buyer, buyer, limit)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	scanned := 0
	for rows.Next() {
		row, err := hgSimScanOrder(rows)
		if err != nil {
			return page, err
		}
		if scanned == 50 {
			page.NextCursor = s.hgSignSimCursor(scope, row.id)
			break
		}
		scanned++
		if status == "" || string(row.Status) == status {
			page.Items = append(page.Items, s.hgSimBuyerView(row))
		}
	}
	return page, rows.Err()
}

func (s *HGSimTradeStore) hgSignSimCursor(scope string, number uint64) string {
	return s.hgSimSignedCursor(scope, strconv.FormatUint(number, 10))
}

func (s *HGSimTradeStore) hgSimSignedCursor(scope, value string) string {
	digest := s.hgSimPrivacyDigest("order-cursor", []byte(scope+"\x00"+value))
	return value + "." + hex.EncodeToString(digest[:16])
}

func (s *HGSimTradeStore) hgSimCursorValue(scope, cursor string) (string, error) {
	value, _, ok := strings.Cut(cursor, ".")
	if !ok || value == "" || len(cursor) > 100 || len(s.addressKey) != 32 ||
		!hmac.Equal([]byte(cursor), []byte(s.hgSimSignedCursor(scope, value))) {
		return "", hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return value, nil
}

func (s *HGSimTradeStore) hgSimCursor(scope, cursor string) (uint64, error) {
	if cursor == "" {
		return math.MaxUint64, nil
	}
	value, err := s.hgSimCursorValue(scope, cursor)
	if err != nil {
		return 0, err
	}
	limit, err := strconv.ParseUint(value, 10, 64)
	if err != nil || limit == 0 {
		return 0, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return limit, nil
}

func (s *HGSimTradeStore) hgSimOrderByRequest(ctx context.Context, buyer, request string) (trade.HGSimOrderView, error) {
	var hash []byte
	var order string
	err := s.db.QueryRowContext(ctx, q.HGSimCommandReadSQL, buyer, "create_order", request).Scan(&hash, &order)
	if errors.Is(err, sql.ErrNoRows) {
		return trade.HGSimOrderView{}, hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	if err != nil {
		return trade.HGSimOrderView{}, err
	}
	return s.HGSimOrder(ctx, buyer, order)
}

func (s *HGSimTradeStore) hgSimReadAddress(ctx context.Context, buyer, id string) (hgSimAddress, error) {
	var box []byte
	if err := s.db.QueryRowContext(ctx, q.HGSimAddressBoxSQL, id, buyer, buyer).Scan(&box); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = hgerrors.New(hgerrors.HGMallOrderNotFound)
		}
		return hgSimAddress{}, err
	}
	return s.hgSimOpenAddress(id, box)
}

func (s *HGSimTradeStore) hgSimOpenAddress(id string, box []byte) (hgSimAddress, error) {
	if s.addressBox == nil || len(box) < 2 || box[0] != 1 {
		return hgSimAddress{}, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	raw, err := s.addressBox.Open(nil, nil, box[1:], []byte(id))
	if err != nil {
		return hgSimAddress{}, err
	}
	var address hgSimAddress
	err = json.Unmarshal(raw, &address)
	return address, err
}

// HGCancelSimOrder 仅关闭本人未付款单；重复取消沿用原终态，关单与支付竞争同一订单行。
func (s *HGSimTradeStore) HGCancelSimOrder(ctx context.Context, buyer, id string) (trade.HGSimOrderView, error) {
	if buyer == "" || !hgID(id) {
		return trade.HGSimOrderView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if err := s.hgCloseSimOrder(ctx, buyer, id, false); err != nil {
		return trade.HGSimOrderView{}, err
	}
	return s.HGSimOrder(ctx, buyer, id)
}

func (s *HGSimTradeStore) hgCloseSimOrder(ctx context.Context, buyer, id string, expired bool) error {
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, buyer, id)
		if err != nil || row.Status == trade.HGSimClosed {
			return err
		}
		if row.paymentStatus != 1 || !trade.HGSimCanTransition(trade.HGSimOrders, row.Status, trade.HGSimClosed) ||
			expired && row.PayDeadline.After(row.ServerNow) {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		for _, update := range []struct {
			sql  string
			args []any
		}{
			{q.HGSimClosePaymentSQL, []any{row.PaymentID}},
			{q.HGCommerceReservationReleaseSQL, []any{id}},
			{q.HGCommerceStockReleaseSQL, []any{row.Quantity, row.Quantity, row.ProductID, row.skuCode, row.Quantity}},
			{q.HGCommerceOrderCloseSQL, []any{id}},
			{q.HGCommerceTradeCloseSQL, []any{id}},
		} {
			if err = hgExactlyOne(tx.ExecContext(ctx, update.sql, update.args...)); err != nil {
				return err
			}
		}
		reason, actor := "CANCELLED", buyer
		if expired {
			reason, actor = "EXPIRED", "system:trade"
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimOrderStateSQL, trade.HGSimClosed, reason, id, row.Version, row.Status)); err != nil {
			return err
		}
		if row.MembershipCard {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGMembershipFulfillmentCloseSQL, id)); err != nil {
				return err
			}
		}
		return s.hgRecordChange(ctx, tx, hgSimChange{order: id, version: row.Version + 1, action: "order.closed", actor: actor, from: row.Status, to: trade.HGSimClosed})
	})
}
