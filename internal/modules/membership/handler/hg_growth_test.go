package handler

import (
	"MLC_GO/internal/modules/membership/model"
	"testing"
)

func TestHGMembershipCursorOpaqueAndStrict(t *testing.T) {
	for _, id := range []uint64{1, 21, 1<<63 + 17, ^uint64(0)} {
		cursor := hgEncodeCursor(id)
		decoded, valid := hgDecodeCursor(cursor)
		if !valid || decoded != id {
			t.Fatalf("游标往返失败：id=%d cursor=%q decoded=%d valid=%v", id, cursor, decoded, valid)
		}
	}
	for _, cursor := range []string{"", "0", "0001", "1", "-1", "18446744073709551616", "not-a-cursor"} {
		if _, valid := hgDecodeCursor(cursor); valid {
			t.Fatalf("无效游标被接受：%q", cursor)
		}
	}
}

func TestHGMembershipGrowthProgress(t *testing.T) {
	levels := []model.HGLevel{{Version: 3, Level: 0, Name: "初始", MinimumEXP: 0},
		{Version: 3, Level: 1, Name: "新星", MinimumEXP: 100}, {Version: 3, Level: 2, Name: "活跃", MinimumEXP: 500},
		{Version: 3, Level: 3, Name: "进阶", MinimumEXP: 1500}, {Version: 3, Level: 4, Name: "资深", MinimumEXP: 5000},
		{Version: 3, Level: 5, Name: "精英", MinimumEXP: 15000}, {Version: 3, Level: 6, Name: "荣耀", MinimumEXP: 50000}}
	view := hgGrowthProgress(model.HGProfile{UserID: "HG_TEST_USER", Experience: 499, Version: 1}, levels)
	if view.Level != 1 || view.ProgressBPS != 9975 || view.RemainingEXP != 1 || view.NextLevel == nil || *view.NextLevel != 2 {
		t.Fatalf("跨等级门槛前的成长展示不准确：%+v", view)
	}
	view = hgGrowthProgress(model.HGProfile{UserID: "HG_TEST_USER", Experience: 50000, Version: 8}, levels)
	if view.Level != 6 || view.ProgressBPS != 10000 || view.RemainingEXP != 0 || view.NextLevel != nil || view.NextLevelEXP != nil {
		t.Fatalf("LV6 终点展示不准确：%+v", view)
	}
}
