package permission

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// 对照已版本化的 IAM 种子 SQL，防止枚举拼写漂移、漏登记或误删；不连接数据库。
func TestHGPermissionEnumMatchesMigrations(t *testing.T) {
	hgExpected := make(map[string]bool)
	hgPattern := regexp.MustCompile(`'([a-z][a-z0-9_]*:[a-z][a-z0-9_]*:[a-z][a-z0-9_]*)'`)
	for _, hgFile := range []string{"000046_create_iam.up.sql", "000047_iam_cutover_security.up.sql", "000048_route_permissions.up.sql", "000051_notification_inbox.up.sql", "000057_user_directory_write.up.sql", "000060_user_delete_dependency_indexes.up.sql", "000073_media_inventory.up.sql", "000075_iam_direct_grant_permission.up.sql", "000078_notification_templates.up.sql", "000083_notification_send_tasks.up.sql", "000085_notification_send_approval.up.sql", "000089_media_admin_actions.up.sql", "000091_media_scenes.up.sql", "000100_commerce_attribute_library.up.sql", "000113_commerce_template_permissions.up.sql", "000119_scan_permissions.up.sql", "000120_trade_simulation_permissions.up.sql"} {
		hgSQL, hgErr := os.ReadFile("../../../migrations/" + hgFile)
		if hgErr != nil {
			t.Fatal(hgErr)
		}
		for _, hgMatch := range hgPattern.FindAllStringSubmatch(string(hgSQL), -1) {
			hgExpected[hgMatch[1]] = true
		}
	}
	hgSeen := make(map[HGPermission]bool)
	for _, hgPermission := range HGPermissions() {
		if hgSeen[hgPermission] || !hgPermission.HGKnown() || !hgExpected[string(hgPermission)] {
			t.Fatalf("权限枚举重复、未登记或与迁移不一致: %s", hgPermission)
		}
		hgSeen[hgPermission] = true
		delete(hgExpected, string(hgPermission))
	}
	if len(hgExpected) > 0 {
		t.Fatalf("迁移权限缺少枚举: %v", hgExpected)
	}
	if HGPermission("").HGKnown() || HGPermission("unknown:resource:read").HGKnown() {
		t.Fatal("未知权限被当作有效枚举")
	}
	hgCopy := HGPermissions()
	hgCopy[0] = "changed"
	if !HGIAMRoleRead.HGKnown() || HGPermission("changed").HGKnown() {
		t.Fatal("返回字典副本改变了权限校验")
	}
}

// 即时授权权限只引导给活动超级管理员，不能让所有原 iam:role:grant 持有人自动获得绕过审批的能力。
func TestHGDirectGrantBootstrap(t *testing.T) {
	hgSQL, err := os.ReadFile("../../../migrations/000075_iam_direct_grant_permission.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(hgSQL)
	if !strings.Contains(text, "r.role_code='super_admin' AND r.status=1") ||
		!strings.Contains(text, "p.permission_code='iam:role:grant_direct'") ||
		!strings.Contains(text, "UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1") {
		t.Fatal("即时授权权限必须仅预置活动超管并推进策略版本")
	}
}

// TestHGUserDirectoryWriteBootstrap 约束新权限的引导授权范围，避免误授予其他内置角色。
func TestHGUserDirectoryWriteBootstrap(t *testing.T) {
	sql, err := os.ReadFile("../../../migrations/000059_bootstrap_user_directory_write.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(sql)
	if !strings.Contains(text, "r.role_code='super_admin' AND r.status=1") ||
		!strings.Contains(text, "p.permission_code='user:directory:write'") ||
		!strings.Contains(text, "UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1") {
		t.Fatal("目录写权限必须仅向活动超级管理员引导授权，并推进策略版本")
	}
}

// TestHGUserDirectoryDeleteBootstrap 防止物理删除权限继承目录编辑权限或自动授予普通角色。
func TestHGUserDirectoryDeleteBootstrap(t *testing.T) {
	sql, err := os.ReadFile("../../../migrations/000060_user_delete_dependency_indexes.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(sql)
	if !strings.Contains(text, "r.role_code='super_admin' AND r.status=1") ||
		!strings.Contains(text, "p.permission_code='user:directory:delete'") ||
		!strings.Contains(text, "UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1") {
		t.Fatal("用户删除权限必须仅授予超级管理员并推进 IAM 版本")
	}
}

// TestHGMediaInventorySuperAdminBootstrap 约束迁移只向超级管理员授予媒体盘点权限，回退不影响其他角色。
func TestHGMediaInventorySuperAdminBootstrap(t *testing.T) {
	up, err := os.ReadFile("../../../migrations/000088_media_inventory_super_admin.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(up)
	if !strings.Contains(text, "INSERT IGNORE INTO iam_role_permissions(role_id,permission_id)") ||
		!strings.Contains(text, "p.permission_code='media:inventory:read'") ||
		!strings.Contains(text, "r.role_code='super_admin' AND r.status=1") ||
		!strings.Contains(text, "UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1") {
		t.Fatal("媒体盘点权限必须仅引导给生效超级管理员并推进 IAM 版本")
	}
	down, err := os.ReadFile("../../../migrations/000088_media_inventory_super_admin.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	text = string(down)
	if !strings.Contains(text, "WHERE r.role_code='super_admin' AND p.permission_code='media:inventory:read'") ||
		!strings.Contains(text, "UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1") ||
		strings.Contains(text, "DELETE FROM iam_permissions") {
		t.Fatal("回退只能撤销超级管理员的媒体盘点权限并推进 IAM 版本")
	}
}
