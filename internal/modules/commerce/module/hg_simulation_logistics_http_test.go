package module

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	user "MLC_GO/internal/modules/user/service"
	router "MLC_GO/internal/pkg/hg_router"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	resp "MLC_GO/internal/response"
)

// hgExerciseSimLogisticsHTTP 向真实路由发送独立渠道签名；只有通过 JWT/IAM、API Guard 与正文验签后才落可信签收。
func hgExerciseSimLogisticsHTTP(ctx context.Context, db *sql.DB, server *httptest.Server, payment, buyer, buyerJWT, carrierJWT, secret string) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	order, err := hgBrowserPaidOrder(ctx, db, payment, buyer)
	if err != nil {
		return err
	}
	var phase, shipment string
	var hold bool
	var delivered sql.NullTime
	var version uint64
	if err := db.QueryRowContext(ctx, q.HGSimFixtureActiveShipmentSQL, order).
		Scan(&phase, &shipment, &hold, &delivered, &version); err != nil ||
		phase != "SHIPPING" || hold || delivered.Valid {
		return fmt.Errorf("签名前履约应处于运输：%s %v", phase, err)
	}
	var previous, previousCarrier, previousWaybill string
	if err := db.QueryRowContext(ctx, q.HGSimFixtureCancelledShipmentSQL, order).
		Scan(&previous, &previousCarrier, &previousWaybill); err != nil || previous == shipment {
		return fmt.Errorf("签名前应保留不同代次的撤销运单：%v", err)
	}
	var linked, carrier, waybill, point, pickup, failure string
	var lease uint64
	var stage uint8
	var start, end, accepted, last sql.NullTime
	var created time.Time
	if err := db.QueryRowContext(ctx, q.HGSimShipmentReadSQL, shipment).
		Scan(&linked, &carrier, &waybill, &point, &start, &end, &pickup, &lease, &failure, &stage, &accepted, &last, &created); err != nil ||
		stage != 3 || linked != order || !accepted.Valid {
		return fmt.Errorf("签名前当前运单应已派送：%d %v", stage, err)
	}
	now := time.Now()
	event := util.GenerateBusinessID("SIGNEDDELIVERY")
	late := util.GenerateBusinessID("SIGNEDLATE")
	older := util.GenerateBusinessID("SIGNEDOLD")
	wrongWaybill := util.GenerateBusinessID("SIGNEDMISMATCH")
	body := func(id, shipment, carrier, waybill, stage string, occurred time.Time) []byte {
		// 键和值都是字符串，JSON 编码没有可失败的输入类型。
		raw, _ := json.Marshal(map[string]string{"eventId": id, "shipmentId": shipment, "carrierCode": carrier,
			"waybillNo": waybill, "type": stage, "occurredAt": occurred.UTC().Format(time.RFC3339Nano)})
		return raw
	}
	raw := body(event, shipment, carrier, waybill, "DELIVERED", now)
	channel, err := hex.DecodeString(secret)
	if err != nil {
		return err
	}
	for _, scenario := range []struct {
		name     string    // 仅日志使用的固定验收场景。
		token    string    // 真实隔离 JWT，不随结果输出。
		signedAt time.Time // 空表示缺渠道签名，否则为签名时间。
		body     []byte    // 传输正文，含签名后变更字节的反例。
		signed   []byte    // 非空时指定独立签名使用的原始字节。
		status   int       // 预期的语义 HTTP 状态。
		advance  bool      // 本次调用后应处于已签收（包括原样重放）。
	}{
		{"无承运商权限", buyerJWT, now, raw, nil, http.StatusForbidden, false},
		{"无渠道签名", carrierJWT, time.Time{}, raw, nil, http.StatusForbidden, false},
		{"过期渠道签名", carrierJWT, now.Add(-6 * time.Minute), raw, nil, http.StatusForbidden, false},
		{"正文变更", carrierJWT, now, append(bytes.Clone(raw), ' '), raw, http.StatusForbidden, false},
		{"当前运单与旧单号码混用", carrierJWT, now, body(wrongWaybill, shipment, carrier, previousWaybill, "DELIVERED", now), nil, http.StatusNotFound, false},
		{"已撤销代次迟到", carrierJWT, now, body(older, previous, previousCarrier, previousWaybill, "DELIVERED", now), nil, http.StatusOK, false},
		{"当前运单乱序", carrierJWT, now, body(late, shipment, carrier, waybill, "IN_TRANSIT", accepted.Time), nil, http.StatusOK, false},
		{"可信签收", carrierJWT, now, raw, nil, http.StatusOK, true},
		{"原事件重放", carrierJWT, now, raw, nil, http.StatusOK, true},
		{"同事件不同内容", carrierJWT, now, body(event, shipment, carrier, waybill, "OUT_FOR_DELIVERY", now), nil, http.StatusConflict, true},
	} {
		request, err := hgSignedSimBrowserRequest(ctx, server.URL, http.MethodPost, "/simulation/integrations/logistics/events", scenario.token, scenario.body)
		if err != nil {
			return err
		}
		if !scenario.signedAt.IsZero() {
			ts := strconv.FormatInt(scenario.signedAt.Unix(), 10)
			mac := hmac.New(sha256.New, channel)
			_, _ = io.WriteString(mac, "MLC_SIM_LOGISTICS_V1\n"+ts+"\n")
			signed := scenario.signed
			if signed == nil {
				signed = scenario.body
			}
			_, _ = mac.Write(signed)
			request.Header.Set("X-MLC-Logistics-Timestamp", ts)
			request.Header.Set("X-MLC-Logistics-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		res, err := server.Client().Do(request)
		if err != nil {
			return fmt.Errorf("%s HTTP 请求失败：%w", scenario.name, err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
		_ = res.Body.Close()
		if res.StatusCode != scenario.status {
			return fmt.Errorf("%s HTTP %d，预期 %d", scenario.name, res.StatusCode, scenario.status)
		}
		wantPhase, wantVersion := "SHIPPING", version
		if scenario.advance {
			wantPhase, wantVersion = "DELIVERED", version+1
		}
		var active string
		var gotVersion uint64
		err = db.QueryRowContext(ctx, q.HGSimFixtureActiveShipmentSQL, order).Scan(&phase, &active, &hold, &delivered, &gotVersion)
		if err != nil || active != shipment || phase != wantPhase || gotVersion != wantVersion || delivered.Valid != scenario.advance {
			return fmt.Errorf("%s 改变了非预期的履约状态或版本：%s/%d %v", scenario.name, phase, gotVersion, err)
		}
	}
	var inactive bool
	if err := db.QueryRowContext(ctx, q.HGSimFixtureTrackingActiveSQL, previous, older).Scan(&inactive); err != nil || !inactive {
		return fmt.Errorf("已撤销运单事件未保留为非活动审计：%v", err)
	}
	for _, id := range []string{event, late} {
		if err := db.QueryRowContext(ctx, q.HGSimFixtureTrackingActiveSQL, shipment, id).Scan(&inactive); err != nil || inactive {
			return fmt.Errorf("当前运单有效事件未持久化：%v", err)
		}
	}
	if err := db.QueryRowContext(ctx, q.HGSimFixtureTrackingActiveSQL, shipment, wrongWaybill).Scan(&inactive); !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("错误运单号码应无事件记录：%v", err)
	}
	return nil
}

func hgBrowserPaidOrder(ctx context.Context, db *sql.DB, payment, buyer string) (string, error) {
	var order, currency string
	var version uint64
	var amount int64
	var status uint8
	var expires, now time.Time
	err := db.QueryRowContext(ctx, q.HGSimPaymentReadSQL, payment, buyer, buyer).
		Scan(&order, &version, &amount, &currency, &status, &expires, &now)
	if err == nil && status != 2 {
		err = errors.New("测试订单尚未付款")
	}
	return order, err
}

func hgSignedSimBrowserRequest(ctx context.Context, origin, method, inner, token string, raw []byte) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, origin+router.HGCommerceBasePath+inner, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	headers := request.Header
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", resp.HGBusinessMediaType)
	headers.Set("X-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	headers.Set("X-Request-ID", util.GenerateBusinessID("SIMHTTP"))
	headers.Set("X-Device-ID", "isolated-sim-http")
	headers.Set("X-Client-Type", "web")
	headers.Set("X-Client-Version", "1.0.0")
	headers.Set("X-API-Version", "v1")
	headers.Set("X-Language", "zh-CN")
	headers.Set("Authorization", "Bearer "+token)
	path, _, _ := strings.Cut(inner, "?") // 签名路径以模块 StripPrefix 后、不含查询字符串为准。
	hash := sha256.Sum256(raw)
	signed := []string{method, path, headers.Get("X-Timestamp"), headers.Get("X-Request-ID"), headers.Get("X-Device-ID"),
		headers.Get("X-Client-Type"), headers.Get("X-Client-Version"), headers.Get("X-API-Version"), headers.Get("X-Language"),
		hex.EncodeToString(hash[:]), headers.Get("Authorization")}
	mac := hmac.New(sha256.New, user.HGRequestSignatureKey)
	_, _ = io.WriteString(mac, strings.Join(signed, "\n"))
	headers.Set("X-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return request, nil
}
