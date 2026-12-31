package model

import (
	"bytes"
	"crypto/sha256"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"MLC_GO/internal/response/hgerrors"
)

var hgGrantID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

func hgValidUserID(userID string) bool {
	return userID != "" && userID == strings.TrimSpace(userID) && utf8.ValidString(userID) && utf8.RuneCountInString(userID) <= 255
}

// HGRequestDigest 将已校验的业务参数按契约顺序绑定到认证用户和稳定操作名。
// 字段只包含规范化后的有效载荷及路径参数，排除幂等键、追踪信息和敏感凭据。
func HGRequestDigest(userID, operation string, fields ...string) ([sha256.Size]byte, error) {
	if !hgValidUserID(userID) || !hgGrantID.MatchString(operation) {
		return [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	return HGIdentityDigest("membership.request.v1", append([]string{userID, operation}, fields...)...), nil
}

// HGGrantKey 生成 membership_growth_grants 的永久授权键。按规则的 dedup_policy
// 选择实际参与去重的维度，业务日须由权威发生时刻按会员时区计算。
func HGGrantKey(userID, ruleCode, policy, sourceID, businessDate string) ([sha256.Size]byte, error) {
	if !hgValidUserID(userID) || !hgGrantID.MatchString(ruleCode) {
		return [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	switch policy {
	case "user_lifetime":
		sourceID, businessDate = "", ""
	case "user_date":
		sourceID = ""
	case "source_id":
		businessDate = ""
	case "source_date":
		// 同一业务对象在不同业务日分别计入。
	default:
		return [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	if (policy == "source_id" || policy == "source_date") && !hgGrantID.MatchString(sourceID) {
		return [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	if policy == "user_date" || policy == "source_date" {
		if _, err := time.Parse(time.DateOnly, businessDate); err != nil {
			return [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
		}
	}
	return HGIdentityDigest("membership.growth.grant.v1", userID, ruleCode, policy, sourceID, businessDate), nil
}

// HGQualifiedPayloadDigest 对已校验的成长资格事实生成 Inbox 摘要。业务时间按 UTC 毫秒
// 归一，追踪信息、事件 ID 及投递坐标留在各自的字段，避免重投改变摘要。
func HGQualifiedPayloadDigest(userID, ruleCode, sourceType, sourceID string, occurredAt time.Time, spendCent uint64) [sha256.Size]byte {
	return HGIdentityDigest("membership.growth.qualified.v1", userID, ruleCode, sourceType, sourceID,
		strconv.FormatInt(HGPersistedTime(occurredAt).UnixMilli(), 10), strconv.FormatUint(spendCent, 10))
}

// HGCheckReplay 在已命中同一用户和业务键的记录后校验摘要。旧记录缺少有效摘要时
// 交由调用方核实权威事实，禁止据此确认重放成功或重新执行写入。
func HGCheckReplay(stored []byte, incoming [sha256.Size]byte) error {
	if len(stored) != sha256.Size {
		return hgerrors.HGMembershipTemporarilyUnavailable
	}
	if !bytes.Equal(stored, incoming[:]) {
		return hgerrors.HGMembershipIdempotencyConflict
	}
	return nil
}
