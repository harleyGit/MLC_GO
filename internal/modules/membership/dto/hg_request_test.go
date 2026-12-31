package dto

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/response/hgerrors"
)

func TestHGIdempotencyKey(t *testing.T) {
	for _, hgValues := range [][]string{nil, {""}, {"one", "one"}, {"one", "two"}, {"one,two"}, {" a"}, {"a "}, {"a\nb"}, {"键"}, {strings.Repeat("a", 129)}} {
		hgHeaders := http.Header{"Idempotency-Key": hgValues}
		if _, err := HGIdempotencyKey(hgHeaders, ""); !errors.Is(err, hgerrors.HGMembershipInvalidArgument) {
			t.Errorf("未拒绝无效幂等头：%q", hgValues)
		}
	}
	for _, hgKey := range []string{"a", "Order-1:v1.0_2", strings.Repeat("a", 128)} {
		hgHeaders := http.Header{"Idempotency-Key": {hgKey}}
		if hgValue, err := HGIdempotencyKey(hgHeaders, ""); err != nil || hgValue != hgKey {
			t.Errorf("幂等头校验错误：%q %v", hgValue, err)
		}
	}
	hgHeaders := http.Header{"Idempotency-Key": {"Order-1"}}
	if _, err := HGIdempotencyKey(hgHeaders, "order-1"); !errors.Is(err, hgerrors.HGMembershipInvalidArgument) {
		t.Fatal("旧正文标识与幂等头必须逐字节一致")
	}
}

func TestHGOrderIdentityReplay(t *testing.T) {
	hgHeaders := http.Header{"Idempotency-Key": {"Order-1"}}
	hgOrder := func(hgBody, hgUser string) [32]byte {
		t.Helper()
		var hgRequest HGCreateOrderRequest
		if err := json.Unmarshal([]byte(hgBody), &hgRequest); err != nil {
			t.Fatal(err)
		}
		hgKey, hgDigest, err := hgRequest.HGOrderIdentity(hgHeaders, hgUser)
		if err != nil || hgKey != "Order-1" {
			t.Fatalf("会员建单摘要错误：%q %v", hgKey, err)
		}
		return hgDigest
	}
	const hgBody = `{"quote_id":"q1","agreement_version":"v1"}`
	hgOriginal := hgOrder(hgBody, "u1")
	if hex.EncodeToString(hgOriginal[:]) != "52b9bfcb8196109a40287849adc42a4bb2200c601dbb4b147e38f4a12c936028" {
		t.Fatalf("建单摘要编码变化：%x", hgOriginal)
	}
	hgReplay := hgOrder(`{ "agreement_version":"v1", "request_id":"Order-1", "quote_id":"q1" }`, "u1")
	if err := model.HGCheckReplay(hgOriginal[:], hgReplay); err != nil {
		t.Fatalf("等价正文重放失败：%v", err)
	}
	for _, hgChanged := range []string{`{"quote_id":"q2","agreement_version":"v1"}`, `{"quote_id":"q1","agreement_version":"v2"}`} {
		hgError := model.HGCheckReplay(hgOriginal[:], hgOrder(hgChanged, "u1"))
		hgDefinition := hgerrors.Resolve(hgError)
		if !errors.Is(hgError, hgerrors.HGMembershipIdempotencyConflict) || hgDefinition.HTTPStatus != 409 || hgDefinition.Retryable {
			t.Fatalf("同键异载荷必须返回不可自动重试的 409：%+v", hgDefinition)
		}
	}
	if hgOriginal == hgOrder(hgBody, "u2") {
		t.Fatal("摘要未绑定认证用户")
	}
	hgOther, err := model.HGRequestDigest("u1", "purchase.quote", "q1", "v1")
	if err != nil || hgOriginal == hgOther {
		t.Fatal("摘要未绑定操作")
	}
}

func TestHGQuoteIdentity(t *testing.T) {
	hgHeaders := http.Header{"Idempotency-Key": {"quote:1"}}
	hgRequest := HGQuoteRequest{PlanCode: "VIP_365D", Action: "renew", AgreementVersion: "v1"}
	_, hgFirst, err := hgRequest.HGQuoteIdentity(hgHeaders, "u1")
	if err != nil {
		t.Fatal(err)
	}
	hgRequest.Action = "upgrade"
	_, hgSecond, err := hgRequest.HGQuoteIdentity(hgHeaders, "u1")
	if err != nil || hgFirst == hgSecond {
		t.Fatal("报价动作变化必须改变摘要")
	}
	hgRequest.Action = "unknown"
	if _, _, err := hgRequest.HGQuoteIdentity(hgHeaders, "u1"); !errors.Is(err, hgerrors.HGMembershipInvalidArgument) {
		t.Fatal("未拒绝非法报价动作")
	}
}
