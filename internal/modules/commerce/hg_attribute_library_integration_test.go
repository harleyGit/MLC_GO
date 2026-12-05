package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHGCommerceAttributeLibraryMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 100)
	actor := util.GenerateBusinessID("ATTRADMIN")
	code := "test_" + strings.ToLower(util.GenerateULID())
	s := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	created, err := s.HGWriteAttributeLibrary(ctx, actor, HGAttributeLibraryItem{
		Code: code, Name: "测试饰面", GroupCode: "appearance", DataType: "enum", Enabled: true, DefaultValues: []string{"black"},
		Options: []HGStandardAttributeOption{{ID: "black", Label: "黑色", Hex: "#222222", Enabled: true}, {ID: "white", Label: "白色", Enabled: true}},
	}, true)
	if err != nil || created.Version != 1 || created.ID == "" {
		t.Fatalf("创建公共属性失败：%+v %v", created, err)
	}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, query := range []string{q.HGCommerceFixtureRemoveAttributeOptionsSQL, q.HGCommerceFixtureRemoveAttributeSQL} {
			if _, err := db.ExecContext(clean, query, created.ID); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminAuditSQL, actor, created.ID); err != nil {
			t.Error(err)
		}
	})
	retry := created
	retry.ID, retry.Version = "", 0
	if same, err := s.HGWriteAttributeLibrary(ctx, actor, retry, true); err != nil || same.ID != created.ID {
		t.Fatalf("同一编码及正文应重放：%v %v", same, err)
	}
	page, err := s.HGAttributeLibraryPage(ctx, actor, "", "测试饰面", true)
	if err != nil || len(page.List) != 1 || page.List[0].ID != created.ID || page.List[0].OptionCount != 2 {
		t.Fatalf("中文前缀查询失败：%+v %v", page, err)
	}
	edit, err := s.HGAttributeLibraryDetail(ctx, actor, created.ID)
	if err != nil || len(edit.Options) != 2 || len(edit.DefaultValues) != 1 || edit.DefaultValues[0] != "black" {
		t.Fatalf("编辑需回填标准值和默认：%+v %v", edit, err)
	}
	edit.Name = "可编辑饰面"
	edit.Options = edit.Options[:1]
	saved, err := s.HGWriteAttributeLibrary(ctx, actor, edit, false)
	if err != nil || saved.Version != 2 || len(saved.Options) != 2 || saved.Options[1].Enabled {
		t.Fatalf("标准值不能被物理删除：%+v %v", saved, err)
	}
	if err = s.HGDisableAttributeLibrary(ctx, actor, edit.ID, 1); !errors.Is(err, ErrHGConflict) {
		t.Fatalf("停用不能覆盖另一人修改：%v", err)
	}
	if err = s.HGDisableAttributeLibrary(ctx, actor, edit.ID, 2); err != nil {
		t.Fatal(err)
	}
	disabled, err := s.HGAttributeLibraryDetail(ctx, actor, edit.ID)
	if err != nil || disabled.Enabled || disabled.Version != 3 {
		t.Fatalf("应保留已停用属性：%+v %v", disabled, err)
	}
	if _, err = HGNewService(HGNewRepository(db), nil).HGAttributeLibraryDetail(ctx, actor, edit.ID); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("无授权不可访问属性库：%v", err)
	}
}

func TestHGAttributeMeasurementUsesExactDimensions(t *testing.T) {
	gb, ok := hgAttributeNumber("measurement", "storage", "1 GB")
	if !ok {
		t.Fatal("标准计量未通过")
	}
	gib, ok := hgAttributeNumber("measurement", "storage", "1 GiB")
	if !ok || gb.Cmp(gib) >= 0 {
		t.Fatalf("GB 与 GiB 不能混用：%v %v", gb, gib)
	}
	if _, ok = hgAttributeNumber("measurement", "mass", "2 mL"); ok {
		t.Fatal("质量须拒绝体积单位")
	}
}
