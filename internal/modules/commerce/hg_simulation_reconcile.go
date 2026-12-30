package commerce

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

const (
	hgSimAuditOrder   = "ORDER"
	hgSimAuditAccount = "ACCOUNT"
	hgSimAuditLedger  = "LEDGER"
	hgSimAuditEvent   = "EVENT"
)

var hgSimAuditScopes = [...]string{hgSimAuditOrder, hgSimAuditAccount, hgSimAuditLedger, hgSimAuditEvent}

type hgSimAuditMetric struct {
	ok    atomic.Uint64 // 本进程提交完成的扫描页数；跳过其他实例已认领的页不计入。
	fails atomic.Uint64 // 探测或写回失败的批次，游标留在原位置。
	open  atomic.Int64  // 工作进程最近观测到的未结案数量，1001 表示至少 1001。
	last  atomic.Int64  // 最近成功扫描的 Unix 秒，未扫描时为零。
	sweep atomic.Int64  // 本进程观察到的最近扫至末尾时间，Unix 秒。
}

type hgSimAuditFinding struct {
	subject string // 本范围稳定业务主键，事件使用数据库行号。
	reason  string // 固定原因码；无差异时为空。
	account string // 需阻止拨款或调账的账户；不适用时为空。
	peer    string // 复式交易另一账户；不适用时为空。
}

// HGStartSimReconcileWorker 在独占装配后按主键续作，每次最多推进一个页面；不在事务内调用外部服务。
func HGStartSimReconcileWorker(s *HGSimTradeStore, trackInbox bool) *HGExpiryWorker {
	if s == nil {
		return nil
	}
	next := 0
	return hgStartCommerceBatch(func(ctx context.Context) error {
		index := next
		next = (next + 1) % len(hgSimAuditScopes)
		scope := hgSimAuditScopes[index]
		metric := &s.reconcileMetrics[index]
		worked, wrapped, err := s.hgReconcilePage(ctx, scope, trackInbox)
		if err != nil {
			metric.fails.Add(1)
			return err
		}
		var open int64
		if err := s.db.QueryRowContext(ctx, q.HGSimAuditOpenCountSQL, scope).Scan(&open); err != nil {
			metric.fails.Add(1)
			return err
		}
		metric.open.Store(open)
		if worked {
			now := time.Now().Unix()
			metric.ok.Add(1)
			metric.last.Store(now)
			if wrapped {
				metric.sweep.Store(now)
			}
		}
		return nil
	}, 2*time.Second, "模拟交易对账")
}

// HGWriteSimReconcileMetrics 读取内存采样，普通实例不暴露这些序列；标签固定为四类核对范围。
func (s *HGSimTradeStore) HGWriteSimReconcileMetrics(w io.Writer) {
	if s == nil {
		return
	}
	for _, declaration := range []string{
		"# TYPE mlc_sim_reconcile_pages_total counter",
		"# TYPE mlc_sim_reconcile_errors_total counter",
		"# TYPE mlc_sim_reconcile_open_cases gauge",
		"# TYPE mlc_sim_reconcile_last_success_timestamp_seconds gauge",
		"# TYPE mlc_sim_reconcile_last_sweep_timestamp_seconds gauge",
	} {
		fmt.Fprintln(w, declaration)
	}
	for index, scope := range hgSimAuditScopes {
		m := &s.reconcileMetrics[index]
		fmt.Fprintf(w, "mlc_sim_reconcile_pages_total{scope=%q} %d\n", scope, m.ok.Load())
		fmt.Fprintf(w, "mlc_sim_reconcile_errors_total{scope=%q} %d\n", scope, m.fails.Load())
		fmt.Fprintf(w, "mlc_sim_reconcile_open_cases{scope=%q} %d\n", scope, m.open.Load())
		fmt.Fprintf(w, "mlc_sim_reconcile_last_success_timestamp_seconds{scope=%q} %d\n", scope, m.last.Load())
		fmt.Fprintf(w, "mlc_sim_reconcile_last_sweep_timestamp_seconds{scope=%q} %d\n", scope, m.sweep.Load())
	}
}

func (s *HGSimTradeStore) hgReconcilePage(ctx context.Context, scope string, trackInbox bool) (worked, wrapped bool, err error) {
	err = s.hgTransact(ctx, func(tx *sql.Tx) error {
		worked, wrapped = false, false
		var cursor string
		if err := tx.QueryRowContext(ctx, q.HGSimAuditCursorLockSQL, scope).Scan(&cursor); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil // 另一实例正在处理该范围。
			}
			return err
		}
		page, err := hgSimAuditPage(ctx, tx, scope, cursor, trackInbox)
		if err != nil {
			return err
		}
		for _, finding := range page {
			if scope == hgSimAuditOrder {
				finding.reason, err = hgSimAuditOrderReason(ctx, tx, finding.subject)
				if err != nil {
					return err
				}
			}
			if err := hgSimSaveFinding(ctx, tx, scope, finding); err != nil {
				return err
			}
		}
		worked, wrapped = true, len(page) == 0
		next := ""
		if !wrapped {
			next = page[len(page)-1].subject
		}
		_, err = tx.ExecContext(ctx, q.HGSimAuditCursorSaveSQL, next, next, scope)
		return err
	})
	return
}

func hgSimAuditPage(ctx context.Context, tx *sql.Tx, scope, cursor string, trackInbox bool) ([]hgSimAuditFinding, error) {
	var query string
	args := []any{cursor}
	switch scope {
	case hgSimAuditOrder:
		query = q.HGSimAuditOrderIDsSQL
	case hgSimAuditAccount:
		query = q.HGSimAuditAccountPageSQL
	case hgSimAuditLedger:
		query = q.HGSimAuditLedgerPageSQL
	case hgSimAuditEvent:
		if cursor == "" {
			cursor = "0"
		}
		value, err := strconv.ParseUint(cursor, 10, 64)
		if err != nil {
			return nil, err
		}
		query, args = q.HGSimAuditEventPageSQL, []any{value, trackInbox}
	default:
		return nil, errors.New("未知模拟对账范围")
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]hgSimAuditFinding, 0, 64)
	for rows.Next() {
		var row hgSimAuditFinding
		columns := []any{&row.subject}
		if scope != hgSimAuditOrder {
			columns = append(columns, &row.reason, &row.account, &row.peer)
		}
		if err := rows.Scan(columns...); err != nil {
			return nil, err
		}
		page = append(page, row)
	}
	return page, rows.Err()
}

func hgSimAuditOrderReason(ctx context.Context, db hgTemplateQuerier, order string) (string, error) {
	var reason string
	err := db.QueryRowContext(ctx, q.HGSimAuditOrderSQL, order, order).Scan(&reason)
	return reason, err
}

func hgSimSaveFinding(ctx context.Context, tx *sql.Tx, scope string, finding hgSimAuditFinding) error {
	if finding.reason == "" {
		_, err := tx.ExecContext(ctx, q.HGSimAuditCaseResolveSQL, scope, finding.subject)
		return err
	}
	_, err := tx.ExecContext(ctx, q.HGSimAuditCaseOpenSQL, scope, finding.subject, finding.reason, finding.account, finding.peer)
	return err
}

// hgSimCheckAccountAudit 在既有账户锁之后短点查，历史异常或头部金额漂移均阻止拨款／调账。
func hgSimCheckAccountAudit(ctx context.Context, tx *sql.Tx, account string) error {
	var open, mismatch bool
	if err := tx.QueryRowContext(ctx, q.HGSimAuditOpenAccountSQL, account, account).Scan(&open); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, q.HGSimAuditAccountPointSQL, account).Scan(&mismatch); err != nil {
		return err
	}
	if open || mismatch {
		return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	return nil
}

type hgSimAuditCase struct {
	Scope   string    `json:"scope"`   // 固定核对范围。
	Subject string    `json:"subject"` // 仅内部业务主键，不含账户凭证、地址或轨迹原文。
	Reason  string    `json:"reason"`  // 服务端异常原因码。
	FirstAt time.Time `json:"firstAt"` // 首次观察 UTC 时间。
	LastAt  time.Time `json:"lastAt"`  // 最近发现未恢复的 UTC 时间。
}

// HGSimReconcileCases 只向拥有模拟交易运维读取权限的用户返回有界异常工单。
func (h *HGHandler) HGSimReconcileCases(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	store := h.simulation
	binding := "reconcile:" + actor
	scope, subject := "", ""
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		key, err := store.hgSimCursorValue(binding, cursor)
		var found bool
		var abbreviated string
		abbreviated, subject, found = strings.Cut(key, ":")
		for _, candidate := range hgSimAuditScopes {
			if candidate[:1] == abbreviated {
				scope = candidate
				break
			}
		}
		if err != nil || !found || scope == "" || !hgID(subject) {
			hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
			return
		}
	}
	rows, err := store.db.QueryContext(ctx, q.HGSimAuditCasesSQL, scope, scope, subject)
	if err != nil {
		hgError(w, r, err)
		return
	}
	defer rows.Close()
	page := struct {
		Items    []hgSimAuditCase    `json:"items"`      // 最多 50 笔待核工单。
		Next     string              `json:"nextCursor"` // 同一运营账号的短游标；结束时为空。
		Channels []payment.HGChannel `json:"channels"`   // 当前站点能否受理各方式，不含具体订单和账户信息。
	}{Items: make([]hgSimAuditCase, 0, 50), Channels: store.channels.HGAvailability(store.acceptNew && store.pin != nil)}
	for rows.Next() {
		var issue hgSimAuditCase
		if err = rows.Scan(&issue.Scope, &issue.Subject, &issue.Reason, &issue.FirstAt, &issue.LastAt); err != nil {
			hgError(w, r, err)
			return
		}
		if len(page.Items) == 50 {
			last := page.Items[49]
			page.Next = store.hgSimSignedCursor(binding, last.Scope[:1]+":"+last.Subject)
			break
		}
		page.Items = append(page.Items, issue)
	}
	hgCheckoutResult(w, r, page, rows.Err())
}
