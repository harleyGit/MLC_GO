package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"time"

	"MLC_GO/internal/modules/membership/repository"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/go-sql-driver/mysql"
)

func hgBackfillMembershipProfiles(cfg config.HGMySQLConfig, limit int) error {
	if cfg.Host != "127.0.0.1" && cfg.Host != "::1" && cfg.Host != "localhost" {
		return errors.New("会员档案回填仅允许本机 MySQL")
	}
	driver := mysql.Config{User: cfg.User, Passwd: cfg.Password, Net: "tcp", Addr: net.JoinHostPort(cfg.Host, cfg.Port), DBName: cfg.Database}
	db, err := sql.Open("mysql", driver.FormatDSN())
	if err != nil {
		return errors.New("无法初始化会员档案回填数据库")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var version uint64
	var dirty bool
	if err := db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || version < 137 || dirty {
		return errors.New("会员档案回填要求已应用迁移 000137 且版本状态干净")
	}
	batch, err := repository.HGNewRepository(db, "").HGBackfillProfiles(ctx, limit)
	if err != nil {
		var dbErr *mysql.MySQLError
		if errors.As(err, &dbErr) {
			return fmt.Errorf("会员档案回填数据库错误 %d", dbErr.Number)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("会员档案回填本批超时，可重试原水位")
		}
		return err
	}
	fmt.Printf("scanned=%d last_id=%d target_id=%d done=%t\n", batch.Scanned, batch.LastID, batch.TargetID, batch.LastID == batch.TargetID)
	return nil
}
