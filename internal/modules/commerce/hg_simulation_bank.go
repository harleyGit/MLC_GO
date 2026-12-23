package commerce

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"math/big"
	"strconv"
	"time"

	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/go-sql-driver/mysql"
)

const (
	hgSimAccountBuyer    = "BUYER"    // 本人支付和原路退款使用的虚拟卡账户。
	hgSimAccountEscrow   = "ESCROW"   // 当前订单担保；跨订单资金不能合并为公共余额。
	hgSimAccountShop     = "SHOP"     // 已核实店铺的隔离结算余额。
	hgSimAccountIssuance = "ISSUANCE" // 按开户用户分片的虚拟发行科目，允许负余额。
)

// HGSimCardView 是本人虚拟卡响应，只有业务 ID 和展示尾号。
type HGSimCardView struct {
	ID           string `json:"cardId"`               // 平台生成的虚拟卡业务 ID。
	Last4        string `json:"last4"`                // 四位尾号，无支付凭证能力。
	BalanceMinor int64  `json:"balanceMinor,string"`  // 本人可用模拟人民币分。
	Policy       uint64 `json:"policyVersion,string"` // 该卡首次发放时锁定的策略版本。
	Frozen       bool   `json:"frozen"`               // true 拒绝支出，允许原路退款。
	Simulation   bool   `json:"simulation"`           // 永远为 true，不可提现或兑换。
}

// HGSimBankEntry 是单个账户的一侧分录，只返回授权主体的金额变化。
type HGSimBankEntry struct {
	ID                string    `json:"ledgerRef"`                // 模拟账本交易业务 ID。
	Kind              string    `json:"kind"`                     // 稳定业务类型。
	DeltaMinor        int64     `json:"deltaMinor,string"`        // 本账户变动，模拟人民币分。
	BalanceAfterMinor int64     `json:"balanceAfterMinor,string"` // 同账户入账后的模拟人民币分。
	Version           uint64    `json:"version,string"`           // 本账户流水排序和核对版本。
	CreatedAt         time.Time `json:"createdAt"`                // UTC 入账时间，毫秒精度。
}

// HGSimBankPage 是有界账户流水响应，游标为下一页最高可读账户版本。
type HGSimBankPage struct {
	Items      []HGSimBankEntry `json:"items"`      // 本页最多 20 条，按账户版本降序。
	NextCursor string           `json:"nextCursor"` // 空值表示已读完。
}

type hgSimAccount struct {
	kind    string // 权威账户类型，只有发行科目允许透支。
	balance int64  // 锁定余额，模拟人民币分。
	version uint64 // 当前账户版本，增量分录写入下一版。
	frozen  bool   // 账户的支出门禁；原路退款不受影响。
	control uint64 // 冻结与解冻版本；独立于分录版本。
}

type hgSimTransfer struct {
	kind   string // 服务端定义的业务类型；不是客户端输入。
	id     string // 来源业务永久唯一键。
	debit  string // 服务端解析的借方账户 ID。
	credit string // 服务端解析的贷方账户 ID。
	amount int64  // 模拟人民币正整数分。
}

func hgSimReadCard(ctx context.Context, db hgTemplateQuerier, owner string) (HGSimCardView, string, error) {
	var card HGSimCardView
	var account string
	err := db.QueryRowContext(ctx, q.HGSimCardReadSQL, owner, owner).Scan(&card.ID, &account, &card.Last4, &card.Policy, &card.BalanceMinor, &card.Frozen)
	card.Simulation = true
	return card, account, err
}

// HGSimCard 仅查询本人已激活的虚拟卡，不隐式开卡或重复增发。
func (s *HGSimTradeStore) HGSimCard(ctx context.Context, owner string) (HGSimCardView, error) {
	card, _, err := hgSimReadCard(ctx, s.db, owner)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return card, err
}

// HGActivateSimCard 锁定一次用户行，以卡归属唯一键及 INIT:用户 ID 保证首次发放只提交一次。
func (s *HGSimTradeStore) HGActivateSimCard(ctx context.Context, owner string) (HGSimCardView, error) {
	var result HGSimCardView
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		var userID string
		if err := tx.QueryRowContext(ctx, q.HGSimCardUserLockSQL, owner, owner).Scan(&userID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return hgerrors.New(hgerrors.HGCommonNotFound)
			}
			return err
		}
		card, _, err := hgSimReadCard(ctx, tx, userID)
		if err == nil {
			result = card
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !s.acceptNew {
			return hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
		}
		var policyEnabled bool
		if err = tx.QueryRowContext(ctx, q.HGSimPolicyReadSQL).Scan(&card.Policy, &card.BalanceMinor, &policyEnabled); err != nil {
			return err
		}
		if !policyEnabled {
			return hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
		}
		number, err := rand.Int(rand.Reader, big.NewInt(10000))
		if err != nil {
			return err
		}
		card.ID, card.Last4 = util.GenerateBusinessID("SIMCARD"), fmt.Sprintf("%04d", number.Int64())
		account, err := hgSimEnsureAccount(ctx, tx, hgSimAccountBuyer, userID)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, q.HGSimCardInsertSQL, card.ID, userID, account, card.Last4, card.Policy); err != nil {
			return err
		}
		if card.BalanceMinor > 0 {
			source, err := hgSimEnsureAccount(ctx, tx, hgSimAccountIssuance, hgSimIssuanceOwner(userID))
			if err != nil {
				return err
			}
			if _, err = hgSimPostTransfer(ctx, tx, hgSimTransfer{"INIT", userID, source, account, card.BalanceMinor}); err != nil {
				return err
			}
		}
		result = card
		return nil
	})
	// 结果未知时调用方重查本人卡或重放激活；数据库的用户锁和业务唯一键防止重复发放。
	return result, err
}

func hgSimIssuanceOwner(user string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(user))
	return fmt.Sprintf("%02d", hash.Sum32()%64)
}

func hgSimEnsureAccount(ctx context.Context, tx *sql.Tx, kind, owner string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, q.HGSimAccountFindSQL, kind, owner).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	id = util.GenerateBusinessID("SIMACC")
	_, err = tx.ExecContext(ctx, q.HGSimAccountInsertSQL, id, kind, owner)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		err = tx.QueryRowContext(ctx, q.HGSimAccountFindSQL, kind, owner).Scan(&id)
	}
	return id, err
}

func hgSimLockAccount(ctx context.Context, tx *sql.Tx, id string) (hgSimAccount, error) {
	var account hgSimAccount
	err := tx.QueryRowContext(ctx, q.HGSimAccountLockSQL, id).Scan(&account.kind, &account.balance, &account.version, &account.frozen, &account.control)
	return account, err
}

func hgSimTransferAmounts(debit, credit hgSimAccount, amount int64) (int64, int64, error) {
	if amount <= 0 || debit.version == math.MaxUint64 || credit.version == math.MaxUint64 ||
		debit.balance < math.MinInt64+amount || credit.balance > math.MaxInt64-amount {
		return 0, 0, hgerrors.New(hgerrors.HGCommonConflict)
	}
	if debit.frozen {
		return 0, 0, hgerrors.New(hgerrors.HGPaymentCardFrozen)
	}
	if debit.kind != hgSimAccountIssuance && debit.balance < amount {
		return 0, 0, hgerrors.New(hgerrors.HGPaymentBalanceInsufficient)
	}
	return debit.balance - amount, credit.balance + amount, nil
}

// hgSimPostTransfer 要求调用者已锁定关联业务事实；按账户 ID 固定顺序检查金额与幂等并原子追加两条分录。
func hgSimPostTransfer(ctx context.Context, tx *sql.Tx, command hgSimTransfer) (string, error) {
	return hgSimPostCheckedTransfer(ctx, tx, command, nil)
}

// hgSimPostCheckedTransfer 可在固定账户锁序完成后复核高风险操作的账户快照。
func hgSimPostCheckedTransfer(ctx context.Context, tx *sql.Tx, command hgSimTransfer, check func(hgSimAccount, hgSimAccount) error) (string, error) {
	if command.debit == command.credit {
		return "", hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	first, second := command.debit, command.credit
	if second < first {
		first, second = second, first
	}
	debit, err := hgSimLockAccount(ctx, tx, first)
	if err != nil {
		return "", err
	}
	credit, err := hgSimLockAccount(ctx, tx, second)
	if err != nil {
		return "", err
	}
	if first != command.debit {
		debit, credit = credit, debit
	}
	if check != nil {
		if err = check(debit, credit); err != nil {
			return "", err
		}
	}
	var id, previousDebit, previousCredit string
	var previousAmount int64
	err = tx.QueryRowContext(ctx, q.HGSimLedgerReplaySQL, command.kind, command.id).Scan(&id, &previousDebit, &previousCredit, &previousAmount)
	if err == nil {
		if previousDebit != command.debit || previousCredit != command.credit || previousAmount != command.amount {
			return "", hgerrors.New(hgerrors.HGPaymentIdempotencyConflict)
		}
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if command.kind == "SETTLEMENT" || command.kind == "ADJUST" {
		if err := hgSimCheckAccountAudit(ctx, tx, first); err != nil {
			return "", err
		}
		if err := hgSimCheckAccountAudit(ctx, tx, second); err != nil {
			return "", err
		}
	}
	debitAfter, creditAfter, err := hgSimTransferAmounts(debit, credit, command.amount)
	if err != nil {
		return "", err
	}
	id = util.GenerateBusinessID("SIMLEDGER")
	if _, err = tx.ExecContext(ctx, q.HGSimLedgerInsertSQL, id, command.kind, command.id, command.debit, command.credit, command.amount); err != nil {
		return "", err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimAccountUpdateSQL, debitAfter, command.debit, debit.version)); err != nil {
		return "", err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimAccountUpdateSQL, creditAfter, command.credit, credit.version)); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, q.HGSimEntryInsertSQL, id, command.debit, debit.version+1, -command.amount, debitAfter,
		id, command.credit, credit.version+1, command.amount, creditAfter)
	return id, err
}

// HGSimCardEntries 仅按本人卡对应的账户版本有界续页，另一侧账户不进入响应。
func (s *HGSimTradeStore) HGSimCardEntries(ctx context.Context, owner, cardID, cursor string) (HGSimBankPage, error) {
	page := HGSimBankPage{Items: make([]HGSimBankEntry, 0, 20)}
	card, account, err := hgSimReadCard(ctx, s.db, owner)
	if errors.Is(err, sql.ErrNoRows) || err == nil && card.ID != cardID {
		return page, hgerrors.New(hgerrors.HGCommonNotFound)
	}
	if err != nil {
		return page, err
	}
	through := uint64(math.MaxUint64)
	if cursor != "" {
		through, err = strconv.ParseUint(cursor, 10, 64)
		if err != nil || through == 0 {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimCardEntriesSQL, account, through)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item HGSimBankEntry
		if err = rows.Scan(&item.ID, &item.Kind, &item.DeltaMinor, &item.BalanceAfterMinor, &item.Version, &item.CreatedAt); err != nil {
			return page, err
		}
		if len(page.Items) == 20 {
			page.NextCursor = strconv.FormatUint(item.Version, 10)
			break
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}
