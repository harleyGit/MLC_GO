package model

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// HGConfigRelease 是会员配置发布包的审批证据，底层配置内容按领域和版本冻结。
type HGConfigRelease struct {
	ID          string            // 发布包唯一标识。
	Kind        string            // 领域编码 level、growth_rule、benefit 或 plan。
	Version     uint64            // 同领域配置版本，从 1 开始。
	Revision    uint64            // 状态变更的乐观锁版本，从 1 开始。
	Status      string            // legacy 为兼容快照，其余状态沿用 membership_config_releases。
	EffectiveAt time.Time         // 生效起点 UTC 毫秒，旧等级未知时为零值。
	Author      string            // 申请人或历史快照来源，迁移来源不代表审批。
	Approver    string            // 审批人，未审批为空。
	ApprovalID  uint64            // IAM 审批记录，未提审为 0。
	ScopeType   string            // IAM 授权范围，平台级为 global。
	ScopeID     string            // 授权对象标识，global 为空。
	Checksum    [sha256.Size]byte // 按稳定顺序计算的版本内容 SHA-256。
	PublishedAt time.Time         // 发布动作的 UTC 毫秒时间，未发布为零值。
	DisabledAt  time.Time         // 停用动作的 UTC 毫秒时间，未停用为零值。
}

// HGValidateConfigRelease 校验版本身份、审批和发布时间。兼容快照只能描述可证实的历史事实。
func HGValidateConfigRelease(hgRelease HGConfigRelease) error {
	if strings.TrimSpace(hgRelease.ID) == "" || strings.TrimSpace(hgRelease.Kind) == "" ||
		hgRelease.Version == 0 || hgRelease.Revision == 0 || strings.TrimSpace(hgRelease.Author) == "" ||
		hgRelease.ScopeType == "" || (hgRelease.ScopeType == "global") != (hgRelease.ScopeID == "") ||
		hgRelease.Checksum == [sha256.Size]byte{} {
		return errors.New("会员配置版本标识、授权范围或摘要无效")
	}
	if hgRelease.EffectiveAt.IsZero() && !(hgRelease.Status == "legacy" && hgRelease.Kind == "level") {
		return errors.New("会员配置缺少生效时间")
	}
	if hgRelease.Approver != "" && (hgRelease.ApprovalID == 0 || strings.TrimSpace(hgRelease.Approver) == "" ||
		strings.EqualFold(hgRelease.Approver, hgRelease.Author)) {
		return errors.New("会员配置审批证据无效或申请人自审")
	}
	switch hgRelease.Status {
	case "legacy":
		if (hgRelease.Kind != "level" && hgRelease.Kind != "growth_rule") || hgRelease.Approver != "" || hgRelease.ApprovalID != 0 {
			return errors.New("兼容配置不能补造审批记录")
		}
	case "draft", "in_review":
	case "approved", "rejected", "published", "disabled":
		if hgRelease.Approver == "" {
			return errors.New("会员配置缺少审批人")
		}
	default:
		return errors.New("会员配置状态无效")
	}
	if (hgRelease.Status == "published" || hgRelease.Status == "disabled") != !hgRelease.PublishedAt.IsZero() ||
		(hgRelease.Status == "disabled") != !hgRelease.DisabledAt.IsZero() ||
		(!hgRelease.DisabledAt.IsZero() && hgRelease.DisabledAt.Before(hgRelease.PublishedAt)) {
		return errors.New("会员配置发布或停用时间无效")
	}
	return nil
}

// HGValidateConfigTransition 对照已冻结的版本。发布后的唯一允许变更是按修订号停用。
func HGValidateConfigTransition(hgOld, hgNew HGConfigRelease) error {
	if err := HGValidateConfigRelease(hgNew); err != nil {
		return err
	}
	if hgOld.ID != hgNew.ID || hgOld.Kind != hgNew.Kind || hgOld.Version != hgNew.Version ||
		hgNew.Revision <= hgOld.Revision || hgNew.Revision-hgOld.Revision != 1 ||
		hgOld.Status == "legacy" || hgOld.Status == "disabled" || hgNew.Status == "legacy" {
		return errors.New("会员配置版本或修订号冲突")
	}
	switch hgOld.Status {
	case "draft":
		if hgNew.Status == "draft" || hgNew.Status == "in_review" {
			return nil
		}
	case "in_review":
		if hgNew.Status == "approved" || hgNew.Status == "rejected" {
			return nil
		}
	case "approved":
		if hgNew.Status == "published" && hgOld.Checksum == hgNew.Checksum && hgOld.EffectiveAt.Equal(hgNew.EffectiveAt) &&
			hgOld.Author == hgNew.Author && hgOld.Approver == hgNew.Approver && hgOld.ApprovalID == hgNew.ApprovalID &&
			hgOld.ScopeType == hgNew.ScopeType && hgOld.ScopeID == hgNew.ScopeID {
			return nil
		}
	case "published":
		hgOld.Status = "disabled"
		hgOld.Revision++
		hgOld.DisabledAt = hgNew.DisabledAt
		if hgOld != hgNew {
			return errors.New("已发布会员配置不可修改")
		}
		return nil
	}
	return errors.New("会员配置状态转换无效")
}

// HGValidateLevelConfig 校验同一版本按 LV0 至 LV6 排列的完整门槛，单位为整数 EXP。
func HGValidateLevelConfig(hgLevels []HGLevel) error {
	if len(hgLevels) != 7 || hgLevels[0].MinimumEXP != 0 {
		return errors.New("会员等级必须覆盖 LV0 至 LV6 且从 0 EXP 开始")
	}
	for hgIndex, hgLevel := range hgLevels {
		if hgLevel.Version == 0 || hgLevel.Version != hgLevels[0].Version || int(hgLevel.Level) != hgIndex ||
			strings.TrimSpace(hgLevel.Name) == "" || hgLevel.MinimumEXP > HGMaxExperience ||
			(hgIndex > 0 && hgLevel.MinimumEXP <= hgLevels[hgIndex-1].MinimumEXP) {
			return errors.New("会员等级版本、名称或门槛无效")
		}
	}
	return nil
}

// HGRuleConfig 是成长规则版本的完整可校验内容。旧规则可能缺少扩展元数据。
type HGRuleConfig struct {
	HGRule                // 规则标识、版本、发放参数、日上限及启停。
	EffectiveAt time.Time // UTC 毫秒起点，含此时刻。
	EndAt       time.Time // UTC 毫秒截止，不含此时刻，零值为无显式截止。
	EventType   string    // 权威事件或内部命令名称。
	SourceType  string    // 业务来源类别，与成长流水一致。
	Formula     string    // 固定奖励 fixed 或按合格净实付 commerce_net_paid。
	Dedup       string    // 业务去重策略，按用户日期、终身、来源或来源日期。
	PolicyJSON  []byte    // 发布包中的业务范围及风控参数，仅作为数据读取。
}

// HGValidateRuleConfigs 校验待发布规则，含停用规则也须绑定已接入的可信事件及来源。
// 调用方须传入所有需比较的窗口，同一规则的相邻窗口可以无缝衔接。
func HGValidateRuleConfigs(hgRules []HGRuleConfig) error {
	for _, hgRule := range hgRules {
		var hgPolicy map[string]json.RawMessage
		if err := json.Unmarshal(hgRule.PolicyJSON, &hgPolicy); err != nil || hgPolicy == nil {
			return errors.New("会员成长规则策略必须为 JSON 对象")
		}
		if !hgRule.HGHasTrustedSource() {
			return errors.New("会员成长规则缺少已接入的可信事件与来源绑定")
		}
	}
	return hgValidateRuleWindows(hgRules)
}

// HGHasTrustedSource 只承认当前已接入的事件、规则与来源组合。新来源须先完成权威生产和验证链路。
func (hgRule HGRuleConfig) HGHasTrustedSource() bool {
	switch hgRule.Code {
	case HGCheckInRule:
		return hgRule.EventType == "membership.checkin.requested" && hgRule.SourceType == "CHECKIN" && hgRule.Period == "DAILY"
	case HGStreakCheckInRule:
		return hgRule.EventType == "membership.checkin.streak.achieved" && hgRule.SourceType == "CHECKIN" && hgRule.Period == "SOURCE"
	case "video_like":
		return hgRule.EventType == "membership.growth.qualified" && hgRule.SourceType == "VIDEO" && hgRule.Period == "SOURCE"
	case "order_completed":
		return hgRule.EventType == "membership.growth.order_changed" && hgRule.SourceType == "ORDER" && hgRule.Period == "SOURCE"
	default:
		return false
	}
}

// HGValidateLegacyRuleConfigs 仅供从权威库读取历史发布包。保留未接入来源的旧规则，部分绑定仍拒绝。
// 历史规则的 enabled 描述原始配置，参与发放还须通过 HGHasTrustedSource。
func HGValidateLegacyRuleConfigs(hgRelease HGConfigRelease, hgRules []HGRuleConfig) error {
	if err := HGValidateConfigRelease(hgRelease); err != nil {
		return err
	}
	if hgRelease.Kind != "growth_rule" || hgRelease.Status != "legacy" {
		return errors.New("会员成长历史校验仅接受兼容快照")
	}
	for _, hgRule := range hgRules {
		if hgRule.Version != hgRelease.Version || (hgRule.EventType == "") != (hgRule.SourceType == "") {
			return errors.New("会员成长历史规则版本或来源绑定不完整")
		}
	}
	return hgValidateRuleWindows(hgRules)
}

func hgValidateRuleWindows(hgRules []HGRuleConfig) error {
	if len(hgRules) == 0 {
		return errors.New("会员成长规则配置为空")
	}
	hgOrdered := slices.Clone(hgRules)
	slices.SortFunc(hgOrdered, func(hgA, hgB HGRuleConfig) int {
		if hgA.Code != hgB.Code {
			return strings.Compare(hgA.Code, hgB.Code)
		}
		return hgA.EffectiveAt.Compare(hgB.EffectiveAt)
	})
	for hgIndex, hgRule := range hgOrdered {
		if err := hgValidateRuleConfig(hgRule); err != nil {
			return err
		}
		if hgIndex > 0 && hgOrdered[hgIndex-1].Code == hgRule.Code {
			hgPrevious := hgOrdered[hgIndex-1]
			if hgPrevious.Version >= hgRule.Version || hgPrevious.EndAt.IsZero() || hgRule.EffectiveAt.Before(hgPrevious.EndAt) {
				return errors.New("会员成长规则版本重复、倒退或生效区间重叠")
			}
		}
	}
	return nil
}

func hgValidateRuleConfig(hgRule HGRuleConfig) error {
	if strings.TrimSpace(hgRule.Code) == "" || hgRule.Version == 0 || strings.TrimSpace(hgRule.Name) == "" ||
		hgRule.EffectiveAt.IsZero() || !hgRule.EffectiveAt.Equal(HGPersistedTime(hgRule.EffectiveAt)) ||
		(!hgRule.EndAt.IsZero() && (!hgRule.EndAt.After(hgRule.EffectiveAt) || !hgRule.EndAt.Equal(HGPersistedTime(hgRule.EndAt)))) {
		return errors.New("会员成长规则标识或 UTC 毫秒区间无效")
	}
	if (hgRule.Enabled && hgRule.RewardEXP == 0) || hgRule.RewardEXP > HGMaxExperience ||
		hgRule.MaxDailyEXP > HGMaxExperience || hgRule.MaxDailyCount > 65535 {
		return errors.New("会员成长奖励额度无效")
	}
	switch hgRule.Formula {
	case "fixed":
		if hgRule.Code == "order_completed" || hgRule.SpendStepCent != 0 {
			return errors.New("固定奖励不能配置消费步长")
		}
	case "commerce_net_paid":
		if hgRule.Code != "order_completed" || hgRule.SourceType != "ORDER" || hgRule.SpendStepCent == 0 || hgRule.RewardEXP != 1 {
			return errors.New("净实付奖励必须按订单合格本金整步长发放")
		}
	default:
		return errors.New("会员成长奖励公式不在白名单内")
	}
	if (hgRule.Period == "DAILY" && hgRule.Dedup == "user_date") ||
		(hgRule.Period == "LIFETIME" && hgRule.Dedup == "user_lifetime") ||
		(hgRule.Period == "SOURCE" && (hgRule.Dedup == "source_id" || hgRule.Dedup == "source_date")) {
		return nil
	}
	return errors.New("会员成长规则周期与去重策略不匹配")
}
