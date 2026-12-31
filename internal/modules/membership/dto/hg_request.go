// Package dto 定义会员 HTTP 契约草案，供后续路由和客户端联调使用。
package dto

import (
	"crypto/sha256"
	"net/http"
	"regexp"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/response/hgerrors"
)

var (
	hgIdempotencyKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	hgPurchaseID     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	hgAgreementID    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
)

// HGIdempotencyKey 读取新写接口必需的唯一请求头。兼容正文 request_id 时要求
// 两者逐字节相等，并遵守旧收银台的长度和字符约束。
func HGIdempotencyKey(headers http.Header, legacyRequestID string) (string, error) {
	hgValues := headers.Values("Idempotency-Key")
	if len(hgValues) != 1 || !hgIdempotencyKey.MatchString(hgValues[0]) {
		return "", hgerrors.HGMembershipInvalidArgument
	}
	hgKey := hgValues[0]
	if legacyRequestID != "" && (legacyRequestID != hgKey || !hgPurchaseID.MatchString(legacyRequestID)) {
		return "", hgerrors.HGMembershipInvalidArgument
	}
	return hgKey, nil
}

// HGCreateOrderRequest 是 POST /purchase/orders 的会员报价确认参数。
type HGCreateOrderRequest struct {
	QuoteID          string `json:"quote_id"`             // 本人未过期报价 ID，必填，最多 64 个 ASCII 字符。
	AgreementVersion string `json:"agreement_version"`    // 必填，用户确认的协议版本，须与报价一致。
	RequestID        string `json:"request_id,omitempty"` // 旧端兼容字段，提供时须与幂等头一致。
}

// HGOrderIdentity 返回预约记录的 request_key 和 payload_hash。调用方须传入
// JWT 解析的规范用户 ID，并以同一事务内命中的记录调用 model.HGCheckReplay。
func (hgRequest HGCreateOrderRequest) HGOrderIdentity(headers http.Header, userID string) (string, [sha256.Size]byte, error) {
	hgKey, err := HGIdempotencyKey(headers, hgRequest.RequestID)
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	if !hgPurchaseID.MatchString(hgRequest.QuoteID) || !hgAgreementID.MatchString(hgRequest.AgreementVersion) {
		return "", [sha256.Size]byte{}, hgerrors.HGMembershipInvalidArgument
	}
	hgHash, err := model.HGRequestDigest(userID, "purchase.orders", hgRequest.QuoteID, hgRequest.AgreementVersion)
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	return hgKey, hgHash, nil
}
