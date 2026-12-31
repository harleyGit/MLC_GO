package dto

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/model"
	response "MLC_GO/internal/response"
)

func TestHGMembershipHTTPContract(t *testing.T) {
	hgSeq := uint64(math.MaxUint64)
	hgTime := time.Date(2026, 12, 31, 1, 2, 3, 456000000, time.UTC)
	for _, hgCase := range []struct {
		body   any    // 会员成功载荷。
		status int    // HTTP 成功状态。
		want   string // 精确 JSON 字段和数值类型。
	}{
		{HGProfile{Level: 6, Name: "荣耀用户", Experience: model.HGMaxExperience, CurrentLevelEXP: 50000, ProgressBPS: 10000, Version: hgSeq, ConfigVersion: hgSeq},
			200, `{"level":6,"level_name":"荣耀用户","experience":"9000000000000000","current_level_exp":"50000","next_level":null,"next_level_exp":null,"remaining_exp":"0","progress_bps":10000,"version":"18446744073709551615","config_version":"18446744073709551615"}`},
		{HGExperiencePage{Items: []HGExperienceItem{{ID: hgSeq, Seq: &hgSeq, RuleCode: "order_completed", RuleVersion: hgSeq, SourceType: "ORDER", Delta: -5, BalanceAfter: 495, CreatedAt: hgTime, OriginalRef: &hgSeq}}, NextCursor: "opaque", HasMore: true},
			200, `{"items":[{"ledger_id":"18446744073709551615","seq":"18446744073709551615","rule_code":"order_completed","rule_version":"18446744073709551615","source_type":"ORDER","delta":"-5","balance_after":"495","created_at":"2026-12-31T01:02:03.456Z","original_ref":"18446744073709551615"}],"next_cursor":"opaque","has_more":true}`},
		{HGExperiencePage{Items: []HGExperienceItem{}}, 200, `{"items":[],"next_cursor":"","has_more":false}`},
		{HGCheckIn{Day: "2026-12-31", Delta: 5, LedgerID: hgSeq, Version: hgSeq, Replay: true, CheckedIn: true, StreakDays: 2, Experience: 504, Level: 2},
			200, `{"business_date":"2026-12-31","earned_exp":"5","ledger_id":"18446744073709551615","version":"18446744073709551615","replay":true,"streak_days":2,"streak_earned_exp":"0","streak_ledger_id":"0","checked_in":true,"experience":"504","level":2}`},
		{HGPublicProfile{UserID: "u1", Level: 4, MembershipType: "vip"}, 200, `{"user_id":"u1","level":4,"membership_type":"vip"}`},
		{HGOrder{FulfillmentStatus: "PENDING"}, 202, `{"order_id":"","order_no":"","payment_intent_id":"","expires_at":null,"fulfillment_status":"PENDING"}`},
	} {
		for _, hgAccept := range []string{"", response.HGBusinessMediaType} {
			hgRequest := httptest.NewRequest(http.MethodGet, "/api/v1/membership/me/profile", nil)
			hgRequest.Header.Set("Accept", hgAccept)
			hgWriter := httptest.NewRecorder()
			response.HGSuccessStatus(hgWriter, hgRequest, hgCase.status, hgCase.body)
			var hgBody struct {
				Code   int             `json:"code"`   // 成功统一使用业务码 200。
				Error  string          `json:"error"`  // 成功时为空。
				Result json.RawMessage `json:"result"` // 默认响应的业务数据。
				Data   json.RawMessage `json:"data"`   // v2 响应的业务数据。
			}
			if err := json.Unmarshal(hgWriter.Body.Bytes(), &hgBody); err != nil {
				t.Fatal(err)
			}
			hgPayload := hgBody.Result
			if hgAccept == response.HGBusinessMediaType {
				hgPayload = hgBody.Data
			}
			var hgCompact bytes.Buffer
			if err := json.Compact(&hgCompact, hgPayload); err != nil {
				t.Fatal(err)
			}
			if hgWriter.Code != hgCase.status || hgBody.Code != 200 || hgBody.Error != "" || hgCompact.String() != hgCase.want {
				t.Fatalf("会员成功信封不匹配：%d %s", hgWriter.Code, hgWriter.Body.String())
			}
		}
	}
}

func TestHGQuoteAmountRoundTrip(t *testing.T) {
	hgQuote := HGQuote{QuoteID: "q1", PriceCent: math.MaxInt64, PlanVersion: math.MaxUint64, PolicyVersion: 9007199254740993}
	hgJSON, err := json.Marshal(hgQuote)
	if err != nil {
		t.Fatal(err)
	}
	var hgRead HGQuote
	if err := json.Unmarshal(hgJSON, &hgRead); err != nil || hgRead != hgQuote {
		t.Fatalf("报价金额或版本往返失真：%s %v", hgJSON, err)
	}
	var hgFields map[string]any
	if err := json.Unmarshal(hgJSON, &hgFields); err != nil || hgFields["price_cent"] != "9223372036854775807" || hgFields["policy_version"] != "9007199254740993" || hgFields["plan_version"] != "18446744073709551615" {
		t.Fatalf("金额和版本应为十进制字符串：%s", hgJSON)
	}
}
