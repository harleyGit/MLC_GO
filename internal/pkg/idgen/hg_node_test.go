package idgen

import (
	"testing"
	"time"
)

func TestHGSnowflakeNodeIsolation(t *testing.T) {
	hgEpoch := time.UnixMilli(1767225600000)
	hgNow := hgEpoch.Add(time.Duration(hgMaxTimestamp) * time.Millisecond)
	hgClock := func() time.Time { return hgNow }
	hgIDs := make([]uint64, 0, 3)
	for _, hgNode := range []int64{0, 1023, 0} {
		hgGenerator, hgErr := newHGSnowflake(hgEpoch, hgNode, hgClock, 0)
		if hgErr != nil {
			t.Fatal(hgErr)
		}
		hgID, hgErr := hgGenerator.Generate()
		if hgErr != nil || hgID>>63 != 0 || !HGTimeFromSnowflake(hgEpoch, hgID).Equal(hgNow) {
			t.Fatalf("节点 %d 在最大时间戳返回 %d，错误=%v", hgNode, hgID, hgErr)
		}
		hgIDs = append(hgIDs, hgID)
	}
	if hgIDs[0] == hgIDs[1] || hgIDs[0] != hgIDs[2] {
		t.Fatalf("同一毫秒未体现不同节点隔离及同节点复用冲突：%v", hgIDs)
	}
}

func BenchmarkHGSnowflakeGenerate(hgB *testing.B) {
	hgGenerator, hgErr := NewHGSnowflake(time.UnixMilli(1767225600000), 1)
	if hgErr != nil {
		hgB.Fatal(hgErr)
	}
	hgB.ReportAllocs()
	for hgB.Loop() {
		if _, hgErr := hgGenerator.Generate(); hgErr != nil {
			hgB.Fatal(hgErr)
		}
	}
}
