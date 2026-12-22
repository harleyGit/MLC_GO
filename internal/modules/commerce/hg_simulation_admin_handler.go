package commerce

import (
	"database/sql"
	"net/http"

	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

// HGSimBankAdminRead 由固定路由选择限权、审计的虚拟银行只读操作。
func (h *HGHandler) HGSimBankAdminRead(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := h.hgSimUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := hgContext(r)
		defer cancel()
		params := r.URL.Query()
		switch action {
		case "cards":
			view, err := h.simulation.hgSimBankCards(ctx, actor, params.Get("userId"), params.Get("last4"), params.Get("cursor"))
			hgCheckoutResult(w, r, view, err)
		case "entries":
			view, err := h.simulation.hgSimBankOperatorEntries(ctx, actor, params.Get("accountId"), params.Get("cursor"))
			hgCheckoutResult(w, r, view, err)
		case "policy":
			var view hgSimBankPolicy
			err := h.simulation.hgSimBankRead(ctx, actor, "policy.read", "", func(tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, q.HGSimPolicyReadSQL).Scan(&view.Version, &view.Initial, &view.Enabled)
			})
			hgCheckoutResult(w, r, view, err)
		case "approvals":
			view, err := h.simulation.hgSimBankApprovals(ctx, actor, params.Get("status"), params.Get("cursor"))
			hgCheckoutResult(w, r, view, err)
		case "approval":
			id := params.Get("approvalId")
			if !hgID(id) {
				hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
				return
			}
			var view hgSimBankApproval
			err := h.simulation.hgSimBankRead(ctx, actor, "approval.read", id, func(tx *sql.Tx) error {
				var err error
				view, err = hgSimReadBankApproval(tx.QueryRowContext(ctx, q.HGSimBankApprovalReadSQL, id))
				return err
			})
			hgCheckoutResult(w, r, view, err)
		}
	}
}

// HGSimBankRequestApproval 接受强校验的活动超管提交的申请，首次申请不修改策略或余额。
func (h *HGHandler) HGSimBankRequestApproval(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	var input hgSimBankRequest
	if !ok || !hgDecodeLimit(w, r, &input, 4<<10) || !hgSimCheckCommandKey(w, r, input.RequestID) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimRequestBankApproval(ctx, actor.user, input)
	hgCheckoutResult(w, r, view, err)
}

// HGSimBankDecideApproval 由不同获权超管使用 MFA 原子裁决并入账或拒绝。
func (h *HGHandler) HGSimBankDecideApproval(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	var input hgSimBankDecision
	if !ok || !hgDecodeLimit(w, r, &input, 2<<10) || !hgSimCheckCommandKey(w, r, input.RequestID) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimDecideBankApproval(ctx, actor.user, input)
	hgCheckoutResult(w, r, view, err)
}
