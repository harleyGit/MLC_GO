package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"MLC_GO/internal/modules/membership/model"
	q "MLC_GO/internal/pkg/mysql/queries"
)

// HGConfigRelease 按领域和版本读取发布证据，供历史重放及配置校验使用。草稿和兼容快照保留原始状态。
func (hgRepo *HGRepository) HGConfigRelease(hgCtx context.Context, hgKind string, hgVersion uint64) (model.HGConfigRelease, error) {
	var hgRelease model.HGConfigRelease
	var hgEffective, hgPublished, hgDisabled sql.NullTime
	var hgApprover, hgApprovalID sql.NullString
	var hgChecksum []byte
	hgErr := hgRepo.db.QueryRowContext(hgCtx, q.HGMembershipConfigReleaseSQL, hgKind, hgVersion).Scan(
		&hgRelease.ID, &hgRelease.Kind, &hgRelease.Version, &hgRelease.Revision, &hgRelease.Status, &hgEffective,
		&hgRelease.Author, &hgApprover, &hgApprovalID, &hgRelease.ScopeType, &hgRelease.ScopeID, &hgChecksum,
		&hgPublished, &hgDisabled)
	if hgErr != nil {
		return model.HGConfigRelease{}, hgErr
	}
	if len(hgChecksum) != len(hgRelease.Checksum) {
		return model.HGConfigRelease{}, errors.New("会员配置摘要长度无效")
	}
	copy(hgRelease.Checksum[:], hgChecksum)
	hgRelease.Approver = hgApprover.String
	if hgApprovalID.Valid {
		hgRelease.ApprovalID, hgErr = strconv.ParseUint(hgApprovalID.String, 10, 64)
		if hgErr != nil || hgRelease.ApprovalID == 0 {
			return model.HGConfigRelease{}, errors.New("会员配置审批记录标识无效")
		}
	}
	hgRelease.EffectiveAt = hgEffective.Time.UTC()
	hgRelease.PublishedAt = hgPublished.Time.UTC()
	hgRelease.DisabledAt = hgDisabled.Time.UTC()
	if hgErr := model.HGValidateConfigRelease(hgRelease); hgErr != nil {
		return model.HGConfigRelease{}, hgErr
	}
	return hgRelease, nil
}

// HGConfigLevels 读取指定历史版本的完整等级配置，校验稳定编码和统一生效时间。
func (hgRepo *HGRepository) HGConfigLevels(hgCtx context.Context, hgVersion uint64) ([]model.HGLevel, error) {
	hgRows, hgErr := hgRepo.db.QueryContext(hgCtx, q.HGMembershipConfigLevelsSQL, hgVersion)
	if hgErr != nil {
		return nil, hgErr
	}
	defer hgRows.Close()
	hgLevels := make([]model.HGLevel, 0, 7)
	var hgStart sql.NullTime
	for hgRows.Next() {
		var hgLevel model.HGLevel
		var hgCode sql.NullString
		var hgEffective sql.NullTime
		if hgErr := hgRows.Scan(&hgLevel.Version, &hgLevel.Level, &hgLevel.Name, &hgLevel.MinimumEXP, &hgCode, &hgEffective); hgErr != nil {
			return nil, hgErr
		}
		if len(hgLevels) == 0 {
			hgStart = hgEffective
		}
		if hgLevel.Version != hgVersion || (hgCode.Valid && hgCode.String != "lv"+strconv.Itoa(int(hgLevel.Level))) ||
			hgStart.Valid != hgEffective.Valid || !hgStart.Time.Equal(hgEffective.Time) {
			return nil, errors.New("会员等级配置版本、编码或生效时间不一致")
		}
		hgLevels = append(hgLevels, hgLevel)
	}
	if hgErr := hgRows.Err(); hgErr != nil {
		return nil, hgErr
	}
	if hgErr := model.HGValidateLevelConfig(hgLevels); hgErr != nil {
		return nil, hgErr
	}
	return hgLevels, nil
}

// HGConfigRule 按规则标识和冻结版本读取历史内容。旧版未绑定的来源保持为空。
func (hgRepo *HGRepository) HGConfigRule(hgCtx context.Context, hgCode string, hgVersion uint64) (model.HGRuleConfig, error) {
	return hgScanConfigRule(hgRepo.db.QueryRowContext(hgCtx, q.HGMembershipConfigRuleSQL, hgCode, hgVersion))
}

// HGConfigRules 按权威发布状态选择校验路径。兼容包保留旧来源空值，新增版本必须满足发布白名单。
func (hgRepo *HGRepository) HGConfigRules(hgCtx context.Context, hgVersion uint64) ([]model.HGRuleConfig, error) {
	hgRelease, hgErr := hgRepo.HGConfigRelease(hgCtx, "growth_rule", hgVersion)
	if hgErr != nil {
		return nil, hgErr
	}
	const hgMaxRules = 1024
	hgRows, hgErr := hgRepo.db.QueryContext(hgCtx, q.HGMembershipConfigRulesSQL, hgVersion, hgMaxRules+1)
	if hgErr != nil {
		return nil, hgErr
	}
	defer hgRows.Close()
	var hgRules []model.HGRuleConfig
	for hgRows.Next() {
		hgRule, hgErr := hgScanConfigRule(hgRows)
		if hgErr != nil {
			return nil, hgErr
		}
		if len(hgRules) == hgMaxRules || hgRule.Version != hgVersion {
			return nil, errors.New("会员成长配置包大小或版本异常")
		}
		hgRules = append(hgRules, hgRule)
	}
	if hgErr := hgRows.Err(); hgErr != nil {
		return nil, hgErr
	}
	if hgRelease.Status == "legacy" {
		hgErr = model.HGValidateLegacyRuleConfigs(hgRelease, hgRules)
	} else {
		hgErr = model.HGValidateRuleConfigs(hgRules)
	}
	if hgErr != nil {
		return nil, hgErr
	}
	return hgRules, nil
}

func hgScanConfigRule(hgRow interface{ Scan(...any) error }) (model.HGRuleConfig, error) {
	var hgRule model.HGRuleConfig
	var hgEnd sql.NullTime
	var hgEvent, hgSource, hgFormula, hgDedup sql.NullString
	hgErr := hgRow.Scan(
		&hgRule.Code, &hgRule.Version, &hgRule.Name, &hgRule.RewardEXP, &hgRule.SpendStepCent, &hgRule.Period,
		&hgRule.MaxDailyCount, &hgRule.MaxDailyEXP, &hgRule.Enabled, &hgRule.EffectiveAt, &hgEnd,
		&hgEvent, &hgSource, &hgFormula, &hgDedup, &hgRule.PolicyJSON)
	if hgErr != nil {
		return model.HGRuleConfig{}, hgErr
	}
	hgRule.EffectiveAt = hgRule.EffectiveAt.UTC()
	hgRule.EndAt = hgEnd.Time.UTC()
	hgRule.EventType = hgEvent.String
	hgRule.SourceType = hgSource.String
	hgRule.Formula = hgFormula.String
	hgRule.Dedup = hgDedup.String
	return hgRule, nil
}
