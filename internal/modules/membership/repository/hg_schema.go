package repository

import (
	"context"
	"database/sql"
	"errors"

	q "MLC_GO/internal/pkg/mysql/queries"
)

// hgRequiredMigration 是启用会员读写所必须达到的最低迁移版本。
const hgRequiredMigration = 135

// HGCheckSchemaVersion 在会员模块或成长交易挂钩启动前校验迁移完整，避免运行期表缺失回滚主交易。
func HGCheckSchemaVersion(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("会员权威数据库未配置")
	}
	var version uint64
	var dirty bool
	if err := db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil {
		return err
	}
	if dirty || version < hgRequiredMigration {
		return errors.New("会员数据库迁移版本不足或处于 dirty 状态")
	}
	return nil
}
