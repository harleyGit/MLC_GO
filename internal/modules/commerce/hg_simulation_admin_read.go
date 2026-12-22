package commerce

import (
	"context"
	"database/sql"
	"strconv"

	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/pkg/permission"
	"MLC_GO/internal/response/hgerrors"
)

type hgSimOpsCardPage struct {
	Items      []hgSimOpsCard `json:"items"`      // 最多 50 个模拟买家账户摘要。
	NextCursor string         `json:"nextCursor"` // 同授权主体、用户和尾号筛选的续页标记。
}

type hgSimBankApprovalPage struct {
	Items      []hgSimBankApproval `json:"items"`      // 指定状态最多 50 条审批摘要。
	NextCursor string              `json:"nextCursor"` // 绑定当前主体和状态的续页标记。
}

func (s *HGSimTradeStore) hgSimBankRead(ctx context.Context, actor, action, target string, read func(*sql.Tx) error) error {
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		if err := hgSimBankAuthority(ctx, tx, actor, permission.HGSimBankRead, false, true); err != nil {
			return err
		}
		if err := read(tx); err != nil {
			return err
		}
		return hgSimBankAudit(ctx, tx, actor, action, target, "")
	})
}

func (s *HGSimTradeStore) hgSimBankCards(ctx context.Context, actor, owner, last4, cursor string) (hgSimOpsCardPage, error) {
	view := hgSimOpsCardPage{Items: make([]hgSimOpsCard, 0, 50)}
	if owner != "" && last4 != "" || owner != "" && !hgID(owner) {
		return view, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if last4 != "" {
		n, err := strconv.ParseUint(last4, 10, 16)
		if len(last4) != 4 || err != nil || n > 9999 {
			return view, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
	}
	scope := "bank-cards:" + actor + ":" + owner + ":" + last4
	before, err := s.hgSimBankCursor(scope, cursor)
	if err != nil {
		return view, err
	}
	query, args := q.HGSimOpsCardsSQL, []any{before}
	switch {
	case owner != "":
		query, args = q.HGSimOpsCardsByOwnerSQL, []any{owner, owner, before}
	case last4 != "":
		query, args = q.HGSimOpsCardsByLast4SQL, []any{last4, before}
	}
	err = s.hgSimBankRead(ctx, actor, "cards.read", owner, func(tx *sql.Tx) error {
		view.Items = view.Items[:0]
		view.NextCursor = ""
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			card, err := hgSimReadOpsCard(rows)
			if err != nil {
				return err
			}
			if len(view.Items) == 50 {
				view.NextCursor = s.hgSimSignedCursor(scope, view.Items[49].ID)
				break
			}
			view.Items = append(view.Items, card)
		}
		return rows.Err()
	})
	return view, err
}

func (s *HGSimTradeStore) hgSimBankCursor(scope, cursor string) (string, error) {
	if cursor == "" {
		return "~", nil
	}
	before, err := s.hgSimCursorValue(scope, cursor)
	if err != nil || !hgID(before) {
		return "", hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return before, nil
}

func (s *HGSimTradeStore) hgSimBankApprovals(ctx context.Context, actor, status, cursor string) (hgSimBankApprovalPage, error) {
	view := hgSimBankApprovalPage{Items: make([]hgSimBankApproval, 0, 50)}
	if status == "" {
		status = "PENDING"
	}
	switch status {
	case "PENDING", "APPLIED", "STALE", "REJECTED":
	default:
		return view, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	scope := "bank-approvals:" + actor + ":" + status
	before, err := s.hgSimBankCursor(scope, cursor)
	if err != nil {
		return view, err
	}
	err = s.hgSimBankRead(ctx, actor, "approvals.read", "", func(tx *sql.Tx) error {
		view.Items = view.Items[:0]
		view.NextCursor = ""
		rows, err := tx.QueryContext(ctx, q.HGSimBankApprovalsSQL, status, before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			item, err := hgSimReadBankApproval(rows)
			if err != nil {
				return err
			}
			if len(view.Items) == 50 {
				view.NextCursor = s.hgSimSignedCursor(scope, view.Items[49].ID)
				break
			}
			view.Items = append(view.Items, item)
		}
		return rows.Err()
	})
	return view, err
}

func (s *HGSimTradeStore) hgSimBankOperatorEntries(ctx context.Context, actor, account, cursor string) (HGSimBankPage, error) {
	page := HGSimBankPage{Items: make([]HGSimBankEntry, 0, 20)}
	if !hgID(account) {
		return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	scope := "bank-entries:" + actor + ":" + account
	before, err := s.hgSimCursor(scope, cursor)
	if err != nil {
		return page, err
	}
	err = s.hgSimBankRead(ctx, actor, "entries.read", account, func(tx *sql.Tx) error {
		page.Items = page.Items[:0]
		page.NextCursor = ""
		if _, err := hgSimReadOpsCard(tx.QueryRowContext(ctx, q.HGSimOpsCardByAccountSQL, account)); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, q.HGSimCardEntriesSQL, account, before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var line HGSimBankEntry
			err = rows.Scan(&line.ID, &line.Kind, &line.DeltaMinor, &line.BalanceAfterMinor, &line.Version, &line.CreatedAt)
			if err != nil {
				return err
			}
			if len(page.Items) == 20 {
				page.NextCursor = s.hgSignSimCursor(scope, line.Version)
				break
			}
			page.Items = append(page.Items, line)
		}
		return rows.Err()
	})
	return page, err
}
