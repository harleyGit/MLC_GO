package handler

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/bits"
	"net/http"
	"time"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/modules/membership/service"
	hgcontext "MLC_GO/internal/pkg/hg_context"
	response "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
)

// HGHandler 将本人 JWT 身份绑定到会员读写接口。
type HGHandler struct {
	repo         *repository.HGRepository       // 成长权威仓储，不接受客户端提交的业务事件。
	zone         *time.Location                 // 会员业务日时区，在启动期配置。
	subscription *service.HGSubscriptionService // 平台会员订阅与套餐查询。
	buyer        service.HGTradeBuyer           // 仅隔离收银台开放购买，普通 debug 为空。
}

// HGNewHandler 装配会员 HTTP 边界，仓储和业务时区由模块提供。
func HGNewHandler(repo *repository.HGRepository, zone *time.Location) *HGHandler {
	return &HGHandler{repo: repo, zone: zone}
}

// hgEncodeCursor 编码八字节流水序号，客户端应原样返回。
func hgEncodeCursor(id uint64) string {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], id)
	return base64.RawURLEncoding.EncodeToString(encoded[:])
}

// hgDecodeCursor 仅接受有界且规范的序号游标。资源归属仍由查询中的用户条件约束。
func hgDecodeCursor(cursor string) (uint64, bool) {
	if len(cursor) != base64.RawURLEncoding.EncodedLen(8) {
		return 0, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(decoded) != 8 {
		return 0, false
	}
	id := binary.BigEndian.Uint64(decoded)
	return id, id != 0
}

type hgLevelView struct {
	Level      uint8  `json:"level"`                 // 成长等级，0 至 6。
	Name       string `json:"level_name"`            // 该版本的展示名称。
	MinimumEXP uint64 `json:"minimum_exp,string"`    // 入级所需整数 EXP，十进制字符串。
	Version    uint64 `json:"config_version,string"` // 生效配置版本，十进制字符串。
}

type hgGrowthView struct {
	Level           uint8   `json:"level"`                    // 按当前生效门槛得出的成长等级。
	Name            string  `json:"level_name"`               // 当前等级名称。
	Experience      uint64  `json:"experience,string"`        // 累计整数 EXP，十进制字符串。
	CurrentLevelEXP uint64  `json:"current_level_exp,string"` // 当前等级下限，十进制字符串。
	NextLevel       *uint8  `json:"next_level"`               // 下一等级；LV6 时为 null。
	NextLevelEXP    *uint64 `json:"next_level_exp,string"`    // 下一等级下限；LV6 时为 null。
	RemainingEXP    uint64  `json:"remaining_exp,string"`     // 升级剩余整数 EXP，LV6 时为 0。
	ProgressBPS     uint64  `json:"progress_bps"`             // 当前等级区间进度，范围 0 至 10000。
	Version         uint64  `json:"version,string"`           // 用户成长快照版本。
	ConfigVersion   uint64  `json:"config_version,string"`    // 计算当前视图的等级配置版本。
}

type hgExperienceItem struct {
	ID           uint64    `json:"ledger_id,string"`     // 本人流水 ID，十进制字符串。
	RuleCode     string    `json:"rule_code"`            // 业务稳定规则编码。
	RuleVersion  uint64    `json:"rule_version,string"`  // 发放时使用的规则版本。
	SourceType   string    `json:"source_type"`          // 业务来源类别，不包含他人标识。
	Delta        int64     `json:"delta,string"`         // 变更的整数 EXP，冲正时为负。
	BalanceAfter uint64    `json:"balance_after,string"` // 本次变更后的累计 EXP。
	CreatedAt    time.Time `json:"created_at"`           // 流水创建的 UTC 时刻。
}

type hgExperienceView struct {
	Items      []hgExperienceItem `json:"items"`       // 倒序当前页，最多 20 条，空时为 []。
	NextCursor string             `json:"next_cursor"` // 续页游标，结束时为空。
	HasMore    bool               `json:"has_more"`    // 是否存在下一页。
}

type hgCheckInView struct {
	Day          string `json:"business_date"`            // 服务端计算的 YYYY-MM-DD 业务日期。
	Delta        int64  `json:"earned_exp,string"`        // 当天每日签到发放的 EXP，重复签到返回同一结果。
	LedgerID     uint64 `json:"ledger_id,string"`         // 当天每日签到的唯一流水号。
	Version      uint64 `json:"version,string"`           // 本次提交后权威成长快照版本。
	Replay       bool   `json:"replay"`                   // 是否已完成签到，由本次请求补读原事实。
	StreakDays   uint32 `json:"streak_days"`              // 本次签到后的连续签到天数，范围 1 至 7。
	StreakDelta  int64  `json:"streak_earned_exp,string"` // 本次签到对应的七天周期奖励 EXP，未达成为 0。
	StreakLedger uint64 `json:"streak_ledger_id,string"`  // 七天周期奖励流水号，未发放时为 0。
}

type hgTaskView struct {
	RuleCode       string `json:"rule_code"`               // 稳定成长规则编码。
	Name           string `json:"name"`                    // 当前生效规则名称。
	RewardEXP      uint64 `json:"reward_exp,string"`       // 单次或每周期奖励整数 EXP，十进制字符串。
	Period         string `json:"period"`                  // DAILY 或 SOURCE 规则周期。
	Current        uint32 `json:"current"`                 // 当日已完成次数或当前周期连续签到天数。
	Target         uint32 `json:"target"`                  // 当前阶段目标次数或周期天数。
	EarnedEXP      uint64 `json:"earned_today_exp,string"` // 当前业务日该规则已发放 EXP，十进制字符串。
	CompletedToday bool   `json:"completed_today"`         // 当前业务日是否已完成该任务。
	Enabled        bool   `json:"enabled"`                 // 当前生效规则是否仍允许发放奖励。
}

func hgMembershipUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	user, ok := hgcontext.CurrentUserID(r)
	if !ok {
		response.FailTokenInvalid(w, r, "请先登录")
	}
	return user, ok
}

func hgMembershipError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, repository.HGErrRuleUnavailable):
		response.HGFailError(w, r, http.StatusConflict, response.InvalidParam, hgerrors.New(hgerrors.HGCommonConflict))
	case errors.Is(err, sql.ErrNoRows):
		response.HGFailError(w, r, http.StatusNotFound, response.UserNotFound, hgerrors.New(hgerrors.HGCommonNotFound))
	case errors.Is(err, context.DeadlineExceeded):
		response.HGFailError(w, r, http.StatusServiceUnavailable, response.InternalError, hgerrors.New(hgerrors.HGCommonUnavailable))
	default:
		response.HGFailError(w, r, http.StatusInternalServerError, response.InternalError, err)
	}
}

func hgMembershipInvalid(w http.ResponseWriter, r *http.Request) {
	response.HGFailError(w, r, http.StatusBadRequest, response.InvalidParam, hgerrors.New(hgerrors.HGCommonInvalidParam))
}

// HGLevels 返回完整生效门槛，数值来自 MySQL 配置。
func (h *HGHandler) HGLevels(w http.ResponseWriter, r *http.Request) {
	if _, ok := hgMembershipUser(w, r); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	levels, err := h.repo.HGLevels(ctx)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	items := make([]hgLevelView, len(levels))
	for index, level := range levels {
		items[index] = hgLevelView{Level: level.Level, Name: level.Name, MinimumEXP: level.MinimumEXP, Version: level.Version}
	}
	response.SuccessResult(w, r, items)
}

// HGProfile 只读取本人档案，并按当前配置计算展示等级与升级进度。
func (h *HGHandler) HGProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := hgMembershipUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	profile, err := h.repo.HGProfile(ctx, user)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	levels, err := h.repo.HGLevels(ctx)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	response.SuccessResult(w, r, hgGrowthProgress(profile, levels))
}

func hgGrowthProgress(profile model.HGProfile, levels []model.HGLevel) hgGrowthView {
	level := model.HGLevelForExperience(levels, profile.Experience)
	view := hgGrowthView{Level: level.Level, Name: level.Name, Experience: profile.Experience,
		CurrentLevelEXP: level.MinimumEXP, ProgressBPS: 10000, Version: profile.Version, ConfigVersion: level.Version}
	if int(level.Level)+1 < len(levels) {
		next := levels[level.Level+1]
		view.NextLevel, view.NextLevelEXP = &next.Level, &next.MinimumEXP
		view.RemainingEXP = next.MinimumEXP - profile.Experience
		hi, lo := bits.Mul64(profile.Experience-level.MinimumEXP, 10000)
		view.ProgressBPS, _ = bits.Div64(hi, lo, next.MinimumEXP-level.MinimumEXP)
	}
	return view
}

// HGCheckIn 只接受空请求或空对象，业务日期、版本和 EXP 由服务端确定。
func (h *HGHandler) HGCheckIn(w http.ResponseWriter, r *http.Request) {
	user, ok := hgMembershipUser(w, r)
	if !ok {
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128))
	var input map[string]json.RawMessage
	err := decoder.Decode(&input)
	if err != io.EOF && (err != nil || input == nil || len(input) != 0 || decoder.Decode(new(any)) != io.EOF) {
		hgMembershipInvalid(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := h.repo.HGCheckIn(ctx, user, h.zone)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	response.SuccessResult(w, r, hgCheckInView{
		Day: result.Day, Delta: result.Delta, LedgerID: result.LedgerID, Version: result.Profile.Version, Replay: result.Replay,
		StreakDays: result.StreakDays, StreakDelta: result.StreakDelta, StreakLedger: result.StreakLedger,
	})
}

// HGTasks 返回本人当前已接入权威来源的成长任务及真实完成状态。
func (h *HGHandler) HGTasks(w http.ResponseWriter, r *http.Request) {
	user, ok := hgMembershipUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tasks, err := h.repo.HGTasks(ctx, user, h.zone)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	items := make([]hgTaskView, len(tasks))
	for index, task := range tasks {
		items[index] = hgTaskView{
			RuleCode: task.RuleCode, Name: task.Name, RewardEXP: task.RewardEXP, Period: task.Period,
			Current: task.Current, Target: task.Target, EarnedEXP: task.EarnedEXP,
			CompletedToday: task.CompletedToday, Enabled: task.Enabled,
		}
	}
	response.SuccessResult(w, r, items)
}

// HGExperience 返回本人倒序流水，游标不能改变查询归属。
func (h *HGHandler) HGExperience(w http.ResponseWriter, r *http.Request) {
	user, ok := hgMembershipUser(w, r)
	if !ok {
		return
	}
	var before uint64
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		var valid bool
		before, valid = hgDecodeCursor(cursor)
		if !valid {
			hgMembershipInvalid(w, r)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	entries, next, err := h.repo.HGExperiencePage(ctx, user, before)
	if err != nil {
		hgMembershipError(w, r, err)
		return
	}
	view := hgExperienceView{Items: make([]hgExperienceItem, len(entries)), HasMore: next != 0}
	if next != 0 {
		view.NextCursor = hgEncodeCursor(next)
	}
	for index, entry := range entries {
		view.Items[index] = hgExperienceItem{ID: entry.ID, RuleCode: entry.RuleCode, RuleVersion: entry.RuleVersion,
			SourceType: entry.SourceType, Delta: entry.Delta, BalanceAfter: entry.BalanceAfter, CreatedAt: entry.CreatedAt.UTC()}
	}
	response.SuccessResult(w, r, view)
}
