package membership

import (
	"encoding/json"
	"math"
	"testing"

	"MLC_GO/internal/events"
)

func TestHGGrowthLedgerChangedEnvelope(t *testing.T) {
	hgMeta := events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: 1798675200000, TraceID: "trace-1"}
	hgOriginal := HGGrowthChanged{EventMeta: hgMeta, UserID: "user-1", ProfileVersion: math.MaxUint64, Experience: 9000000000000000, Delta: -5, LevelBefore: 6, LevelAfter: 6}
	hgDraft := HGGrowthLedgerChanged{HGGrowthChanged: hgOriginal, LedgerSeq: math.MaxUint64}
	hgEnvelope, err := events.NewEnvelope(hgDraft)
	if err != nil {
		t.Fatal(err)
	}
	if hgEnvelope.EventName != "membership.experience.changed" || hgEnvelope.EventKey != hgOriginal.UserID || hgEnvelope.EventID == "" || hgEnvelope.Version != 1 || hgEnvelope.TraceID != hgMeta.TraceID {
		t.Fatal("成长消息信封路由、追踪或用户分区错误")
	}
	var hgOld HGGrowthChanged
	if err := json.Unmarshal(hgEnvelope.Payload, &hgOld); err != nil || hgOld != hgOriginal {
		t.Fatalf("原消费者无法读取追加序号的消息：%v", err)
	}
	var hgFields map[string]any
	if err := json.Unmarshal(hgEnvelope.Payload, &hgFields); err != nil || hgFields["ledgerSeq"] != "18446744073709551615" || hgFields["profileVersion"] != "18446744073709551615" || hgFields["delta"] != "-5" || hgFields["experience"] != "9000000000000000" {
		t.Fatalf("成长事件数值类型错误：%s", hgEnvelope.Payload)
	}
	hgLegacy, err := events.NewEnvelope(hgOriginal)
	if err != nil {
		t.Fatal(err)
	}
	var hgRead HGGrowthLedgerChanged
	if err := json.Unmarshal(hgLegacy.Payload, &hgRead); err != nil || hgRead.HGGrowthChanged != hgOriginal || hgRead.LedgerSeq != 0 {
		t.Fatal("旧消息缺少序号时应保留原事实和未编号状态")
	}
}

func TestHGLevelChangedEnvelope(t *testing.T) {
	for _, hgChange := range []string{HGLevelUpgradedEvent, HGLevelDowngradedEvent, HGLevelRecomputedEvent} {
		hgEvent := HGLevelChanged{Change: hgChange, UserID: "u1", OldLevel: 1, NewLevel: 4, GrowthVersion: math.MaxUint64, ConfigVersion: 9007199254740993}
		if hgChange == HGLevelDowngradedEvent {
			hgEvent.OldLevel, hgEvent.NewLevel = 4, 1
		}
		hgEnvelope, err := events.NewEnvelope(hgEvent)
		if err != nil {
			t.Fatal(err)
		}
		if hgEnvelope.EventName != hgChange || hgEnvelope.EventKey != hgEvent.UserID || hgEnvelope.Version != events.EventVersionV1 {
			t.Fatal("等级事件名、版本或分区错误")
		}
		var hgPayload map[string]any
		if err := json.Unmarshal(hgEnvelope.Payload, &hgPayload); err != nil || hgPayload["oldLevel"] != float64(hgEvent.OldLevel) || hgPayload["newLevel"] != float64(hgEvent.NewLevel) || hgPayload["growthVersion"] != "18446744073709551615" || hgPayload["levelConfigVersion"] != "9007199254740993" {
			t.Fatalf("等级事件载荷错误：%s", hgEnvelope.Payload)
		}
	}
}
