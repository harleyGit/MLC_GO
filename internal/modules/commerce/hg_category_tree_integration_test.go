package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestHGCommerceFiveLevelCategoryPolicyMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 99)
	s := HGNewService(HGNewRepository(db), hgCommerceTestReviewer{})
	actor, owner, shop := util.GenerateBusinessID("CA_ADMIN"), util.GenerateBusinessID("CA_OWNER"), util.GenerateBusinessID("CA_SHOP")
	prefix := util.GenerateBusinessID("CA_TREE")
	ids := make([]string, 6)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s_%d", prefix, i+1)
	}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range ids {
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveCategorySQL, id); err != nil {
				t.Error(err)
			}
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminAuditSQL, actor, id); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveMerchantSQL, shop); err != nil {
			t.Error(err)
		}
		if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminAuditSQL, actor, shop); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureMerchantSQL, shop, owner, "树与经营名单集成店铺"); err != nil {
		t.Fatal(err)
	}
	parent := ""
	for i, id := range ids {
		node, err := s.HGCreateCategory(ctx, actor, HGCategoryRequest{CategoryID: id, ParentID: parent, Name: fmt.Sprintf("隔离类目%d", i+1)})
		if i == 5 {
			if !errors.Is(err, ErrHGCategoryParentInvalid) {
				t.Fatalf("第六级必须拒绝：%v", err)
			}
			break
		}
		if err != nil || node.Depth != uint8(i+1) {
			t.Fatalf("深度%d：%+v %v", i+1, node, err)
		}
		parent = node.ID
	}
	policy, err := s.HGShopCategoryPolicy(ctx, actor, HGShopCategoryPolicy{MerchantID: shop, CategoryIDs: []string{ids[4]}}, true)
	if err != nil || policy.Version != 1 {
		t.Fatalf("经营策略保存失败：%+v %v", policy, err)
	}
	page, err := s.HGPublishCategories(ctx, owner, "")
	if err != nil || len(page.List) != 1 || page.List[0].ID != ids[4] || strings.Count(page.List[0].Path, " / ") != 4 {
		t.Fatalf("发布列表需同时遵守路径与店铺名单：%+v %v", page, err)
	}
	if _, err = s.HGTemplate(ctx, owner, ids[3], HGPhysical, 0, false); !errors.Is(err, ErrHGCategoryNotAllowed) {
		t.Fatalf("不能读取不可经营的父节点发布模板：%v", err)
	}
	policy.CategoryIDs = []string{}
	if _, err = s.HGShopCategoryPolicy(ctx, actor, policy, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.HGTemplate(ctx, owner, ids[4], HGPhysical, 0, false); !errors.Is(err, ErrHGCategoryNotAllowed) {
		t.Fatalf("空名单必须拒绝商家使用叶子类目：%v", err)
	}
	if _, err = s.HGList(ctx, owner, "", "public", ids[0]); err != nil {
		t.Fatalf("根目录后代查询失败：%v", err)
	}
}
