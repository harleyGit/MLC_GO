package commerce

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"
	"time"

	"MLC_GO/internal/events"
	bankEvent "MLC_GO/internal/events/order"
	q "MLC_GO/internal/pkg/mysql/queries"
	permission "MLC_GO/internal/pkg/permission"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/go-sql-driver/mysql"
)

const hgSimMaxAdminMinor int64 = 5000000

var hgErrSimApprovalStale = errors.New("模拟银行审批的目标快照已经变化")

type hgSimBankMFA struct {
	Password string `json:"currentPassword"` // 当前登录密码，供 IAM 本次强验证。
	MFACode  string `json:"mfaCode"`         // 本人已启用 TOTP 的一次性验证码。
}

type hgSimBankRequest struct {
	hgSimBankMFA          // 仅在 IAM 强验证中使用，不持久化。
	Kind           string `json:"kind"`                          // ADJUST、POLICY 或 FREEZE。
	AccountID      string `json:"accountId,omitempty"`           // ADJUST/FREEZE 目标模拟买家账户；策略不传。
	Ticket         string `json:"ticket"`                        // 运营唯一工单，自带幂等防重复。
	Reason         string `json:"reason"`                        // 审批原因，不填写实际金融凭据。
	Value          int64  `json:"valueMinor,string"`             // 模拟人民币分，有符号增量或初始发放值。
	Flag           *bool  `json:"flag,omitempty"`                // 是否启用开户或冻结；调账不传。
	Version        uint64 `json:"expectedVersion,string"`        // 调账/冻结的账本版本或开户策略版本。
	ControlVersion uint64 `json:"expectedControlVersion,string"` // 账户风控版本；策略固定为零。
	RequestID      string `json:"requestId"`                     // 原申请稳定幂等键，不包含认证信息。
}

type hgSimBankDecision struct {
	hgSimBankMFA        // IAM 的强验证材料，审批记录不保存。
	ApprovalID   string `json:"approvalId"` // 待审模拟银行申请。
	RequestID    string `json:"requestId"`  // 裁决稳定幂等键。
	Decision     string `json:"decision"`   // approve 或 reject。
}

type hgSimBankApproval struct {
	ID             string     `json:"approvalId"`                    // 申请和资金分录的关联业务标识。
	Kind           string     `json:"kind"`                          // 申请操作。
	AccountID      string     `json:"accountId,omitempty"`           // 模拟买家账户，策略场景为空。
	Ticket         string     `json:"ticket"`                        // 审计工单编号。
	Reason         string     `json:"reason"`                        // 原请求说明。
	Value          int64      `json:"valueMinor,string"`             // 策略或增量，模拟人民币分。
	Flag           bool       `json:"flag"`                          // 目标风控/开户状态。
	Version        uint64     `json:"expectedVersion,string"`        // 发起时的策略或分录版本。
	ControlVersion uint64     `json:"expectedControlVersion,string"` // 独立冻结版本。
	Requester      string     `json:"requesterId"`                   // 发起用户业务 ID。
	Approver       string     `json:"approverId,omitempty"`          // 独立裁决者，待审为空。
	Status         string     `json:"status"`                        // PENDING/APPLIED/REJECTED/STALE。
	ExpiresAt      time.Time  `json:"expiresAt"`                     // 裁决截止 UTC 时间。
	DecidedAt      *time.Time `json:"decidedAt,omitempty"`           // 记录裁决 UTC 时间。
	CreatedAt      time.Time  `json:"createdAt"`                     // 申请发起 UTC 时间。
	now            time.Time  // 主库当前时间，用于决定是否可以入账。
}

type hgSimBankPolicy struct {
	Version uint64 `json:"version,string"`      // 当前开户策略版本。
	Initial int64  `json:"initialMinor,string"` // 尚未开户用户初始模拟分。
	Enabled bool   `json:"enabled"`             // 是否允许新卡开户。
}

type hgSimOpsCard struct {
	ID      string `json:"cardId"`                // 模拟卡业务标识。
	Owner   string `json:"userId"`                // 平台用户业务 ID。
	Last4   string `json:"last4"`                 // 仅展示用尾号，非卡凭据。
	Policy  uint64 `json:"policyVersion,string"`  // 首次发放时的策略版本。
	Account string `json:"accountId"`             // 可申请调账/冻结的模拟账户标识。
	Balance int64  `json:"balanceMinor,string"`   // 模拟分，查询不是授权凭证。
	Version uint64 `json:"version,string"`        // 账本版本。
	Control uint64 `json:"controlVersion,string"` // 单独记录冻结状态变化的版本。
	Frozen  bool   `json:"frozen"`                // 当前是否禁止卡支出。
}

// hgSimBankAuthority 角色及操作权二者都必须来自当前权威数据；审批模式在同一资金事务中复核。
func hgSimBankAuthority(ctx context.Context, db hgTemplateQuerier, actor string, code permission.HGPermission, super, lock bool) error {
	if !hgID(actor) {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	var found int
	check := q.HGSelectIAMManager
	if lock {
		check = q.HGSimBankActiveAdminLockSQL
	}
	err := db.QueryRowContext(ctx, check, actor).Scan(&found)
	if err == nil && super {
		query := q.HGSimBankSuperAdminSQL
		if lock {
			query = q.HGSimBankSuperAdminLockSQL
		}
		err = db.QueryRowContext(ctx, query, actor).Scan(&found)
	}
	if err == nil {
		query := q.HGSelectIAMPermission
		if lock {
			query = q.HGSimBankPermissionLockSQL
		}
		err = db.QueryRowContext(ctx, query, actor, "global", "", code).Scan(&found)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonForbidden)
	}
	return err
}

func hgSimBankAudit(ctx context.Context, tx *sql.Tx, actor, action, target, request string) error {
	_, err := tx.ExecContext(ctx, q.HGSimBankAuditSQL, actor, action, target, request, events.NewEventMeta(ctx).TraceID)
	return err
}

func hgSimReadBankApproval(row interface{ Scan(...any) error }) (hgSimBankApproval, error) {
	var view hgSimBankApproval
	var decided sql.NullTime
	err := row.Scan(&view.ID, &view.Kind, &view.AccountID, &view.Ticket, &view.Reason, &view.Value, &view.Flag,
		&view.Version, &view.ControlVersion, &view.Requester, &view.Approver, &view.Status, &view.ExpiresAt,
		&decided, &view.CreatedAt, &view.now)
	if decided.Valid {
		view.DecidedAt = &decided.Time
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return view, err
}

func hgSimReadOpsCard(row interface{ Scan(...any) error }) (hgSimOpsCard, error) {
	var card hgSimOpsCard
	err := row.Scan(&card.ID, &card.Owner, &card.Last4, &card.Policy, &card.Account, &card.Balance, &card.Version, &card.Control, &card.Frozen)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return card, err
}

func hgSimValidateBankRequest(input hgSimBankRequest) error {
	valid := false
	switch input.Kind {
	case "ADJUST":
		valid = hgID(input.AccountID) && input.Flag == nil && input.Value != 0 &&
			input.Value >= -hgSimMaxAdminMinor && input.Value <= hgSimMaxAdminMinor
	case "POLICY":
		valid = input.AccountID == "" && input.Flag != nil && input.Version > 0 && input.ControlVersion == 0 &&
			input.Value >= 0 && input.Value <= hgSimMaxAdminMinor
	case "FREEZE":
		valid = hgID(input.AccountID) && input.Flag != nil && input.Value == 0
	}
	if !valid || !hgID(input.Ticket) || !hgID(input.RequestID) || !hgText(input.Reason, 240, true) {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return nil
}

func (s *HGSimTradeStore) hgSimRequestBankApproval(ctx context.Context, actor string, input hgSimBankRequest) (hgSimBankApproval, error) {
	if err := hgSimValidateBankRequest(input); err != nil {
		return hgSimBankApproval{}, err
	}
	if err := hgSimBankAuthority(ctx, s.db, actor, permission.HGSimBankAdjustRequest, true, false); err != nil {
		return hgSimBankApproval{}, err
	}
	flag := input.Flag != nil && *input.Flag
	cmd := hgSimCommand{actor: actor, operation: "bank_request", key: input.RequestID,
		hash: hgSimHash(input.Kind, input.AccountID, input.Ticket, input.Reason, strconv.FormatInt(input.Value, 10),
			strconv.FormatBool(flag), strconv.FormatUint(input.Version, 10), strconv.FormatUint(input.ControlVersion, 10))}
	if id, found, err := hgSimReplayCommand(ctx, s.db, cmd); err != nil || found {
		if err != nil {
			return hgSimBankApproval{}, err
		}
		return hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, id))
	}
	if s.pin == nil || s.pin.iam == nil {
		return hgSimBankApproval{}, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	id := util.GenerateBusinessID("SIMBANKOP")
	err := s.pin.iam.HGWithOwnStepUp(ctx, actor, input.Password, input.MFACode, "sim_bank.request", func(tx *sql.Tx) error {
		if err := hgSimBankAuthority(ctx, tx, actor, permission.HGSimBankAdjustRequest, true, true); err != nil {
			return err
		}
		if saved, found, err := hgSimReplayCommand(ctx, tx, cmd); err != nil || found {
			id = saved
			return err
		}
		if err := hgSimBankCheckRequest(ctx, tx, input, flag); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, q.HGSimBankApprovalInsertSQL, id, input.Kind, input.AccountID, input.Ticket, input.Reason,
			input.Value, flag, input.Version, input.ControlVersion, actor)
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
		}
		if err != nil {
			return err
		}
		if err = hgSimBankAudit(ctx, tx, actor, "request", id, input.RequestID); err != nil {
			return err
		}
		return hgSimSaveCommand(ctx, tx, cmd, id)
	})
	if err != nil {
		if saved, found, replayErr := hgSimReplayCommand(ctx, s.db, cmd); replayErr == nil && found {
			return hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, saved))
		}
		return hgSimBankApproval{}, err
	}
	return hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, id))
}

func hgSimBankCheckRequest(ctx context.Context, tx *sql.Tx, input hgSimBankRequest, flag bool) error {
	if input.Kind == "POLICY" {
		var current hgSimBankPolicy
		err := tx.QueryRowContext(ctx, q.HGSimPolicyReadSQL).Scan(&current.Version, &current.Initial, &current.Enabled)
		if err == nil && (current.Version != input.Version || current.Initial == input.Value && current.Enabled == flag) {
			err = hgerrors.New(hgerrors.HGCommonConflict)
		}
		return err
	}
	card, err := hgSimReadOpsCard(tx.QueryRowContext(ctx, q.HGSimOpsCardByAccountSQL, input.AccountID))
	if err != nil {
		return err
	}
	if card.Version != input.Version || card.Control != input.ControlVersion || input.Kind == "FREEZE" && card.Frozen == flag {
		return hgerrors.New(hgerrors.HGCommonConflict)
	}
	if input.Kind == "ADJUST" && (input.Value < -card.Balance || input.Value > math.MaxInt64-card.Balance) {
		return hgerrors.New(hgerrors.HGPaymentBalanceInsufficient)
	}
	return nil
}

func (s *HGSimTradeStore) hgSimDecideBankApproval(ctx context.Context, actor string, input hgSimBankDecision) (hgSimBankApproval, error) {
	if !hgID(input.ApprovalID) || !hgID(input.RequestID) || (input.Decision != "approve" && input.Decision != "reject") {
		return hgSimBankApproval{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if err := hgSimBankAuthority(ctx, s.db, actor, permission.HGSimBankAdjustApprove, true, false); err != nil {
		return hgSimBankApproval{}, err
	}
	view, err := hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, input.ApprovalID))
	if err != nil {
		return view, err
	}
	if err = hgSimIndependentApprover(ctx, s.db, view.Requester, actor); err != nil {
		return hgSimBankApproval{}, err
	}
	cmd := hgSimCommand{actor: actor, operation: "bank_decide", key: input.RequestID, hash: hgSimHash(input.ApprovalID, input.Decision)}
	if _, found, err := hgSimReplayCommand(ctx, s.db, cmd); err != nil || found {
		return view, err
	}
	if view.Status != "PENDING" {
		return view, hgerrors.New(hgerrors.HGCommonConflict)
	}
	if s.pin == nil || s.pin.iam == nil {
		return hgSimBankApproval{}, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	err = s.pin.iam.HGWithOwnStepUp(ctx, actor, input.Password, input.MFACode, "sim_bank.decide", func(tx *sql.Tx) error {
		if err := hgSimBankAuthority(ctx, tx, actor, permission.HGSimBankAdjustApprove, true, true); err != nil {
			return err
		}
		locked, err := hgSimReadBankApproval(tx.QueryRowContext(ctx, q.HGSimBankApprovalLockSQL, input.ApprovalID))
		if err != nil {
			return err
		}
		if err = hgSimIndependentApprover(ctx, tx, locked.Requester, actor); err != nil {
			return err
		}
		if _, found, err := hgSimReplayCommand(ctx, tx, cmd); err != nil || found {
			return err
		}
		if locked.Status != "PENDING" {
			return hgerrors.New(hgerrors.HGCommonConflict)
		}
		return s.hgSimApplyBankDecision(ctx, tx, actor, input, locked, cmd)
	})
	if err != nil {
		if saved, found, replayErr := hgSimReplayCommand(ctx, s.db, cmd); replayErr == nil && found {
			return hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, saved))
		}
		return hgSimBankApproval{}, err
	}
	return hgSimReadBankApproval(s.db.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, input.ApprovalID))
}

func hgSimIndependentApprover(ctx context.Context, db hgTemplateQuerier, requester, approver string) error {
	var same int
	err := db.QueryRowContext(ctx, q.HGSelectIAMGrantSelf, requester, approver).Scan(&same)
	if err == nil {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *HGSimTradeStore) hgSimApplyBankDecision(ctx context.Context, tx *sql.Tx, actor string, input hgSimBankDecision, view hgSimBankApproval, cmd hgSimCommand) error {
	status := "REJECTED"
	var ledger string
	switch {
	case !view.ExpiresAt.After(view.now):
		status = "STALE"
	case input.Decision == "approve":
		var err error
		if err = hgSimBankAuthority(ctx, tx, view.Requester, permission.HGSimBankAdjustRequest, true, false); err == nil {
			ledger, err = hgSimApplyBankApproval(ctx, tx, view)
		}
		if errors.Is(err, hgErrSimApprovalStale) || hgerrors.Resolve(err).Code == hgerrors.HGCommonForbidden {
			status = "STALE"
		} else if err != nil {
			return err
		} else {
			status = "APPLIED"
		}
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimBankApprovalDecideSQL, actor, status, sql.NullString{String: ledger, Valid: ledger != ""}, view.ID)); err != nil {
		return err
	}
	if err := hgSimBankAudit(ctx, tx, actor, status, view.ID, input.RequestID); err != nil {
		return err
	}
	if err := hgSimSaveCommand(ctx, tx, cmd, view.ID); err != nil {
		return err
	}
	return s.outbox.SaveTx(ctx, tx, bankEvent.HGSimBankDecided{EventMeta: events.NewEventMeta(ctx), ApprovalID: view.ID})
}

func hgSimApplyBankApproval(ctx context.Context, tx *sql.Tx, view hgSimBankApproval) (string, error) {
	if view.Kind == "POLICY" {
		var state hgSimBankPolicy
		if err := tx.QueryRowContext(ctx, q.HGSimBankPolicyLockSQL).Scan(&state.Version, &state.Initial, &state.Enabled); err != nil {
			return "", err
		}
		if state.Version != view.Version {
			return "", hgErrSimApprovalStale
		}
		return "", hgExactlyOne(tx.ExecContext(ctx, q.HGSimBankPolicyUpdateSQL, view.Value, view.Flag, view.Version))
	}
	if view.Kind == "FREEZE" {
		account, err := hgSimLockAccount(ctx, tx, view.AccountID)
		if err != nil {
			return "", err
		}
		if !hgSimApprovalMatches(view, account) || account.frozen == view.Flag {
			return "", hgErrSimApprovalStale
		}
		return "", hgExactlyOne(tx.ExecContext(ctx, q.HGSimBankFreezeSQL, view.Flag, view.AccountID, view.Version, view.ControlVersion))
	}
	card, err := hgSimReadOpsCard(tx.QueryRowContext(ctx, q.HGSimOpsCardByAccountSQL, view.AccountID))
	if err != nil {
		return "", err
	}
	if card.Version != view.Version || card.Control != view.ControlVersion {
		return "", hgErrSimApprovalStale
	}
	source, err := hgSimEnsureAccount(ctx, tx, hgSimAccountIssuance, hgSimIssuanceOwner(card.Owner))
	if err != nil {
		return "", err
	}
	debit, credit, amount := source, card.Account, view.Value
	if amount < 0 {
		debit, credit, amount = credit, debit, -amount
	}
	return hgSimPostCheckedTransfer(ctx, tx, hgSimTransfer{"ADJUST", view.ID, debit, credit, amount}, func(from, to hgSimAccount) error {
		target := to
		if view.Value < 0 {
			target = from
		}
		if !hgSimApprovalMatches(view, target) {
			return hgErrSimApprovalStale
		}
		return nil
	})
}

func hgSimApprovalMatches(view hgSimBankApproval, account hgSimAccount) bool {
	return account.kind == hgSimAccountBuyer && account.version == view.Version && account.control == view.ControlVersion
}
