package commerce

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	"MLC_GO/internal/modules/iam"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	rkeys "MLC_GO/internal/pkg/redis"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/argon2"
	"golang.org/x/sync/semaphore"
)

// hgSimPINSecurity 是隔离进程的密码与风险依赖；无 Redis 或 IAM 时支付拒绝授权。
type hgSimPINSecurity struct {
	pepper []byte              // 保存在服务进程内的独立 32 字节 pepper，只用于模拟支付 PIN。
	redis  *redis.Client       // 固定窗口限流，与其它 IAM 计数使用不同 key。
	iam    *iam.HGService      // 已有登录密码和 MFA 复核。
	limit  *semaphore.Weighted // 每进程限制同时运行的昂贵 KDF。
}

// HGConfigureSimPIN 装配启动期防护；密钥格式错误时不开放已声明的模拟部署。
func (s *HGSimTradeStore) HGConfigureSimPIN(cache *redis.Client, authority *iam.HGService, pepperHex string) error {
	pepper, err := hex.DecodeString(pepperHex)
	if len(pepper) != 32 || err != nil || cache == nil || authority == nil {
		return errors.New("模拟支付要求独立 PIN pepper、Redis 限流和 IAM 强验证")
	}
	s.pin = &hgSimPINSecurity{pepper: pepper, redis: cache, iam: authority, limit: semaphore.NewWeighted(4)}
	return nil
}

type hgSimActor struct {
	user    string // JWT 认证买家业务 ID。
	session string // JWT 绑定的可撤销登录会话，不来自业务请求。
	device  string // JWT 已验证的设备标识，用于限流。
	ip      string // 受信接入层提供的来源，未知时为空。
}

type hgSimPINCredential struct {
	salt          []byte       // 独立盐，固定 16 字节。
	digest        []byte       // Argon2id 结果，固定 32 字节。
	pepperVersion uint16       // KDF 与 pepper 配置版本；未知版本停止认证。
	version       uint64       // PIN 重置时推进，授权事务须复核。
	failed        uint8        // 连续失败次数，最多 5。
	lockedUntil   sql.NullTime // 数据库 UTC 截止时间，空值未锁。
}

type hgSimPINInput struct {
	Password string `json:"currentPassword"` // 当前登录密码，仅用于本次 IAM 复核。
	MFACode  string `json:"mfaCode"`         // 本人已启用的 TOTP 动态码，事务中原子消费。
	PIN      string `json:"newPin"`          // 独立六位模拟密码，禁止日志、查询和持久化请求摘要。
}

type hgSimPINState struct {
	Enrolled bool   `json:"enrolled"`       // 已存在专用 PIN 凭证。
	Version  uint64 `json:"version,string"` // 当前凭证版本，初次开设前为 0。
}

func (s *HGSimTradeStore) hgSetSimPIN(ctx context.Context, actor string, input hgSimPINInput, reset bool) (hgSimPINState, error) {
	if s.pin == nil {
		return hgSimPINState{}, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	if _, err := s.HGSimCard(ctx, actor); err != nil {
		return hgSimPINState{}, err
	}
	action := "payment.pin.enroll"
	if reset {
		action = "payment.pin.reset"
	}
	if err := s.pin.hgRate(ctx, "credential_user", actor, 5); err != nil {
		return hgSimPINState{}, err
	}
	salt, digest, err := s.pin.hgNewHash(input.PIN)
	if err != nil {
		return hgSimPINState{}, err
	}
	err = s.pin.iam.HGWithOwnStepUp(ctx, actor, input.Password, input.MFACode, action, func(tx *sql.Tx) error {
		return hgSimStorePIN(ctx, tx, actor, salt, digest, reset)
	})
	if err != nil {
		return hgSimPINState{}, err
	}
	return s.hgSimPINState(ctx, actor)
}

func (s *HGSimTradeStore) hgSimPINState(ctx context.Context, actor string) (hgSimPINState, error) {
	credential, err := hgSimReadPIN(ctx, s.db, actor, false)
	if hgerrors.Resolve(err).Code == hgerrors.HGPaymentPINRequired {
		return hgSimPINState{}, nil
	}
	return hgSimPINState{Enrolled: err == nil, Version: credential.version}, err
}

func hgSimStorePIN(ctx context.Context, tx *sql.Tx, user string, salt, digest []byte, reset bool) error {
	current, err := hgSimReadPIN(ctx, tx, user, true)
	if !reset {
		if err == nil {
			return hgerrors.New(hgerrors.HGCommonConflict)
		}
		if hgerrors.Resolve(err).Code != hgerrors.HGPaymentPINRequired {
			return err
		}
		_, err = tx.ExecContext(ctx, q.HGSimPINInsertSQL, user, salt, digest)
		return err
	}
	if err != nil {
		return err
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGSimPINResetSQL, salt, digest, user, current.version))
}

func hgSimReadPIN(ctx context.Context, db hgTemplateQuerier, owner string, lock bool) (hgSimPINCredential, error) {
	query := q.HGSimPINReadSQL
	if lock {
		query = q.HGSimPINLockSQL
	}
	var pin hgSimPINCredential
	err := db.QueryRowContext(ctx, query, owner, owner).Scan(&pin.salt, &pin.digest, &pin.pepperVersion, &pin.version, &pin.failed, &pin.lockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGPaymentPINRequired)
	}
	return pin, err
}

func hgSimValidPIN(pin string) bool {
	if len(pin) != 6 {
		return false
	}
	for _, digit := range []byte(pin) {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (p *hgSimPINSecurity) hgDerive(pin string, salt []byte) []byte {
	input := hmac.New(sha256.New, p.pepper)
	_, _ = input.Write([]byte(pin))
	// 第 1 版档案：64 MiB、3 次迭代、单 lane、32 字节。入账前复核凭证版本。
	return argon2.IDKey(input.Sum(nil), salt, 3, 64*1024, 1, 32)
}

func (p *hgSimPINSecurity) hgNewHash(pin string) ([]byte, []byte, error) {
	if !hgSimValidPIN(pin) {
		return nil, nil, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if p.limit != nil && !p.limit.TryAcquire(1) {
		return nil, nil, hgerrors.New(hgerrors.HGCommonRateLimited)
	}
	if p.limit != nil {
		defer p.limit.Release(1)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	return salt, p.hgDerive(pin, salt), nil
}

func (p *hgSimPINSecurity) hgVerify(pin string, credential hgSimPINCredential) (bool, error) {
	if credential.pepperVersion != 1 || len(credential.salt) != 16 || len(credential.digest) != 32 {
		return false, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	if !hgSimValidPIN(pin) {
		return false, nil
	}
	if p.limit != nil && !p.limit.TryAcquire(1) {
		return false, hgerrors.New(hgerrors.HGCommonRateLimited)
	}
	if p.limit != nil {
		defer p.limit.Release(1)
	}
	return subtle.ConstantTimeCompare(p.hgDerive(pin, credential.salt), credential.digest) == 1, nil
}

func (p *hgSimPINSecurity) hgRate(ctx context.Context, scope, identity string, maximum int) error {
	if identity == "" {
		return nil
	}
	if p == nil || p.redis == nil {
		return hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	limit, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	allowed, err := p.redis.Eval(limit, rkeys.HGFixedWindowCountLua, []string{rkeys.HGSimPINRateKey(scope, identity)}, 60, maximum).Int()
	if err != nil {
		return hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	if allowed != 1 {
		return hgerrors.New(hgerrors.HGCommonRateLimited)
	}
	return nil
}

type hgSimPaymentTarget struct {
	order        string    // 唯一关联的模拟订单业务 ID。
	orderVersion uint64    // 准备授权时的订单版本。
	amount       int64     // 权威模拟人民币金额，单位分。
	currency     string    // 固定 CNY。
	status       uint8     // payment_order 事实：1 READY、2 PAID、4 CLOSED。
	expires      time.Time // 权威支付截止时间。
	now          time.Time // 同一次 MySQL 查询读取的 UTC 时钟。
}

func hgSimReadPayment(ctx context.Context, db hgTemplateQuerier, owner, payment string) (hgSimPaymentTarget, error) {
	var target hgSimPaymentTarget
	err := db.QueryRowContext(ctx, q.HGSimPaymentReadSQL, payment, owner, owner).Scan(
		&target.order, &target.orderVersion, &target.amount, &target.currency, &target.status, &target.expires, &target.now,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGPaymentOrderNotFound)
	}
	return target, err
}

func (target hgSimPaymentTarget) hgPayable() error {
	if target.currency != trade.HGSimCurrency || target.amount <= 0 {
		return hgerrors.New(hgerrors.HGCommonConflict)
	}
	if target.status != 1 {
		return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	if !target.expires.After(target.now) {
		return hgerrors.New(hgerrors.HGPaymentOrderExpired)
	}
	return nil
}

type hgSimChallenge struct {
	session                  []byte       // 当前会话 ID 摘要。
	channel, attempt         string       // 本次确认的渠道和尝试号，用于复核签发时绑定的请求。
	card                     string       // 挑战绑定的本人卡 ID。
	amount                   int64        // 挑战绑定的模拟人民币分。
	currency                 string       // 挑战绑定的 CNY。
	orderVersion, pinVersion uint64       // 应付款订单及密码凭证的冻结版本。
	expires                  time.Time    // 服务器签发的最迟使用时间。
	used                     sql.NullTime // 已使用挑战的消费时间，空值未消费。
}

func hgSimSessionDigest(session string) []byte {
	digest := sha256.Sum256([]byte(session))
	return digest[:]
}

// hgPaymentBinding 让新授权只能用于发起时的会话、方式和尝试号。旧端签发时没有渠道字段。
func hgPaymentBinding(session, channel, attempt string) []byte {
	if channel == "" {
		return hgSimSessionDigest(session)
	}
	digest := hgSimHash("cashier.v1", session, channel, attempt)
	return digest[:]
}

func hgSimReadChallenge(ctx context.Context, db hgTemplateQuerier, actor hgSimActor, request hgSimConfirmInput, lock bool) (hgSimChallenge, error) {
	query := q.HGSimChallengeReadSQL
	if lock {
		query = q.HGSimChallengeLockSQL
	}
	var challenge hgSimChallenge
	challenge.channel, challenge.attempt = request.Channel, request.AttemptID
	err := db.QueryRowContext(ctx, query, request.ChallengeID, request.PaymentID, actor.user).Scan(
		&challenge.session, &challenge.card, &challenge.amount, &challenge.currency, &challenge.orderVersion,
		&challenge.pinVersion, &challenge.expires, &challenge.used,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGPaymentChallengeInvalid)
	}
	return challenge, err
}

func (c hgSimChallenge) hgValidate(actor hgSimActor, cardID string, payment hgSimPaymentTarget, pin hgSimPINCredential) error {
	if actor.session == "" || subtle.ConstantTimeCompare(c.session, hgPaymentBinding(actor.session, c.channel, c.attempt)) != 1 ||
		c.card != cardID || payment.amount != c.amount || payment.currency != c.currency ||
		payment.orderVersion != c.orderVersion || pin.version != c.pinVersion || c.used.Valid ||
		!c.expires.After(payment.now) {
		return hgerrors.New(hgerrors.HGPaymentChallengeInvalid)
	}
	return nil
}

type hgSimChallengeInput struct {
	PaymentID string `json:"paymentId"` // 本人待支付虚拟卡付款 ID。
	CardID    string `json:"cardId"`    // 本人的当前有效模拟卡 ID。
	Channel   string `json:"channel"`   // 新端显式传 MLC_BANK_CARD，外部渠道不可索取 PIN。
	AttemptID string `json:"attemptId"` // 新端在签发前生成，与确认请求保持一致。
}

type hgSimChallengeView struct {
	ID          string    `json:"challengeId"`        // 一次性挑战，提交或过期后不可再消费。
	OrderID     string    `json:"orderId"`            // 当前报价绑定订单 ID。
	Last4       string    `json:"last4"`              // 界面核对用卡尾号。
	AmountMinor int64     `json:"amountMinor,string"` // 已冻结的模拟人民币分。
	Currency    string    `json:"currency"`           // CNY，由权威支付单提供。
	ExpiresAt   time.Time `json:"expiresAt"`          // UTC 挑战到期时间，最迟不超过订单截止。
	ServerNow   time.Time `json:"serverNow"`          // 签发时权威时钟。
}

func (s *HGSimTradeStore) hgCreateSimChallenge(ctx context.Context, actor hgSimActor, input hgSimChallengeInput) (hgSimChallengeView, error) {
	if !s.acceptNew || s.pin == nil || !s.channels.HGAllowsCard() || input.Channel != "" && input.Channel != payment.HGMLCCard {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	if (input.Channel == "") != (input.AttemptID == "") || input.Channel != "" && !hgID(input.AttemptID) {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if actor.session == "" || !hgID(input.PaymentID) || !hgID(input.CardID) {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	card, err := s.HGSimCard(ctx, actor.user)
	if err != nil {
		return hgSimChallengeView{}, err
	}
	if card.ID != input.CardID {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGCommonNotFound)
	}
	if card.Frozen {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGPaymentCardFrozen)
	}
	target, err := hgSimReadPayment(ctx, s.db, actor.user, input.PaymentID)
	if err != nil {
		return hgSimChallengeView{}, err
	}
	if err = target.hgPayable(); err != nil {
		return hgSimChallengeView{}, err
	}
	credential, err := hgSimReadPIN(ctx, s.db, actor.user, false)
	if err != nil {
		return hgSimChallengeView{}, err
	}
	if credential.lockedUntil.Valid && credential.lockedUntil.Time.After(target.now) {
		return hgSimChallengeView{}, hgerrors.New(hgerrors.HGPaymentPINLocked)
	}
	if err = s.pin.hgRate(ctx, "challenge", actor.user, 16); err != nil {
		return hgSimChallengeView{}, err
	}
	token := make([]byte, 32)
	if _, err = rand.Read(token); err != nil {
		return hgSimChallengeView{}, err
	}
	expiry := target.now.Add(2 * time.Minute)
	if target.expires.Before(expiry) {
		expiry = target.expires
	}
	view := hgSimChallengeView{hex.EncodeToString(token), target.order, card.Last4, target.amount, target.currency, expiry, target.now}
	err = s.hgTransact(ctx, func(tx *sql.Tx) error {
		// 与扣款及取消共用订单锁；授权尚未发往第三方，重新授权只需使旧 PIN 挑战失效。
		row, lockErr := hgSimLockOrder(ctx, tx, actor.user, target.order)
		if lockErr != nil {
			return lockErr
		}
		if row.PaymentID != input.PaymentID || row.Version != target.orderVersion || row.paymentStatus != 1 ||
			row.AmountMinor != target.amount || row.Currency != target.currency || !row.ServerNow.Before(expiry) {
			return hgerrors.New(hgerrors.HGPaymentChallengeInvalid)
		}
		view.ServerNow = row.ServerNow
		return hgSavePaymentChallenge(ctx, tx, actor, input, target, credential.version, &view)
	})
	if err != nil {
		return hgSimChallengeView{}, err
	}
	return view, nil
}

// hgSavePaymentChallenge 在同一订单锁下复用首次授权，禁止重试延长有效期。幂等摘要不包含密码。
func hgSavePaymentChallenge(ctx context.Context, tx *sql.Tx, actor hgSimActor, input hgSimChallengeInput, target hgSimPaymentTarget, pinVersion uint64, view *hgSimChallengeView) error {
	command := hgSimCommand{actor: actor.user, operation: "payment.authorize", key: input.AttemptID,
		hash: hgSimHash(input.PaymentID, input.Channel, input.CardID)}
	if input.AttemptID != "" {
		id, exists, err := hgSimReplayCommand(ctx, tx, command)
		if err != nil {
			if hgerrors.Resolve(err).Code == hgerrors.HGCommonIdempotencyConflict {
				return hgerrors.New(hgerrors.HGPaymentIdempotencyConflict)
			}
			return err
		}
		if exists {
			challenge, err := hgSimReadChallenge(ctx, tx, actor, hgSimConfirmInput{
				PaymentID: input.PaymentID, ChallengeID: id, Channel: input.Channel, AttemptID: input.AttemptID,
			}, true)
			if err != nil {
				return err
			}
			target.now = view.ServerNow
			if err = challenge.hgValidate(actor, input.CardID, target, hgSimPINCredential{version: pinVersion}); err != nil {
				return err
			}
			view.ID, view.ExpiresAt = id, challenge.expires
			return nil
		}
		if err = hgSimSaveCommand(ctx, tx, command, view.ID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, q.HGPaymentExpireChallengesSQL, input.PaymentID, actor.user); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, q.HGSimChallengeInsertSQL, view.ID, input.PaymentID, actor.user,
		hgPaymentBinding(actor.session, input.Channel, input.AttemptID), input.CardID, target.amount,
		target.currency, target.orderVersion, pinVersion, view.ExpiresAt)
	return err
}

type hgSimConfirmInput struct {
	Channel     string `json:"channel"`     // 必须与签发请求匹配；旧卡客户端可不传。
	PaymentID   string `json:"paymentId"`   // 本人订单支付 ID。
	CardID      string `json:"cardId"`      // 挑战绑定的卡标识。
	ChallengeID string `json:"challengeId"` // 一次性挑战 ID，只在本次提交使用。
	AttemptID   string `json:"attemptId"`   // 网络超时保持原尝试 ID，用于查询权威结果。
	PIN         string `json:"pin"`         // 瞬时模拟 PIN，不能成为幂等摘要或日志内容。
}

type hgSimPINProof struct {
	version uint64 // 事务外验证时读取的 PIN 版本；事务内须复核。
	match   bool   // KDF 比对结果；不能由客户端提供。
}

func (s *HGSimTradeStore) hgPrepareSimPIN(ctx context.Context, actor hgSimActor, input hgSimConfirmInput, target hgSimPaymentTarget) (hgSimPINProof, error) {
	challenge, err := hgSimReadChallenge(ctx, s.db, actor, input, false)
	if err != nil {
		return hgSimPINProof{}, err
	}
	pin, err := hgSimReadPIN(ctx, s.db, actor.user, false)
	if err != nil {
		return hgSimPINProof{}, err
	}
	if err = challenge.hgValidate(actor, input.CardID, target, pin); err != nil {
		return hgSimPINProof{}, err
	}
	if pin.lockedUntil.Valid && pin.lockedUntil.Time.After(target.now) {
		return hgSimPINProof{}, hgerrors.New(hgerrors.HGPaymentPINLocked)
	}
	for _, item := range []struct {
		scope, identity string
		maximum         int
	}{
		{"pay_user", actor.user, 12},
		{"pay_id", input.PaymentID, 12},
		{"pay_device", actor.device, 30},
		{"pay_ip", actor.ip, 300},
	} {
		if err = s.pin.hgRate(ctx, item.scope, item.identity, item.maximum); err != nil {
			return hgSimPINProof{}, err
		}
	}
	match, err := s.pin.hgVerify(input.PIN, pin)
	return hgSimPINProof{version: pin.version, match: match}, err
}

func hgSimConsumePIN(ctx context.Context, tx *sql.Tx, actor hgSimActor, input hgSimConfirmInput, target hgSimPaymentTarget, proof hgSimPINProof) (hgerrors.Code, error) {
	challenge, err := hgSimReadChallenge(ctx, tx, actor, input, true)
	if err != nil {
		return 0, err
	}
	pin, err := hgSimReadPIN(ctx, tx, actor.user, true)
	if err != nil {
		return 0, err
	}
	if pin.version != proof.version {
		return 0, hgerrors.New(hgerrors.HGPaymentChallengeInvalid)
	}
	if err = challenge.hgValidate(actor, input.CardID, target, pin); err != nil {
		return 0, err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimChallengeConsumeSQL, input.ChallengeID)); err != nil {
		return 0, err
	}
	return hgSimApplyPINResult(ctx, tx, actor.user, pin, target.now, proof.match)
}

func hgSimApplyPINResult(ctx context.Context, tx *sql.Tx, actor string, pin hgSimPINCredential, now time.Time, match bool) (hgerrors.Code, error) {
	if pin.lockedUntil.Valid && pin.lockedUntil.Time.After(now) {
		return hgerrors.HGPaymentPINLocked, nil
	}
	if match && pin.failed == 0 && !pin.lockedUntil.Valid {
		return 200, nil
	}
	var count uint8
	var until any
	code := hgerrors.Code(200)
	if !match {
		count = 1
		if !pin.lockedUntil.Valid {
			count += pin.failed
		}
		code = hgerrors.HGPaymentPINInvalid
		if count >= 5 {
			count = 5
			until = now.Add(15 * time.Minute)
			code = hgerrors.HGPaymentPINLocked
		}
	}
	return code, hgExactlyOne(tx.ExecContext(ctx, q.HGSimPINUpdateFailuresSQL, count, until, actor, pin.version))
}
