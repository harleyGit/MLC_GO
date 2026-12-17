package main

import (
	"MLC_GO/internal/modules/commerce"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/go-sql-driver/mysql"
)

// hgBackfillCommerceSpecs 显式运行一个有界写入批次；打印上次成功位置，可在失败或暂停后续跑。
func hgBackfillCommerceSpecs(cfg config.HGMySQLConfig, after commerce.HGSpecBackfillCursor, limit int) error {
	driver := mysql.Config{User: cfg.User, Passwd: cfg.Password, Net: "tcp", Addr: net.JoinHostPort(cfg.Host, cfg.Port), DBName: cfg.Database}
	db, err := sql.Open("mysql", driver.FormatDSN())
	if err != nil {
		return errors.New("无法初始化商品规格回填数据库")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var version uint64
	var dirty bool
	if err = db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || version < 116 || dirty {
		return errors.New("商品规格回填要求已应用迁移 000116 且迁移状态干净")
	}
	next, processed, done, err := commerce.HGBackfillProductSpecValues(ctx, db, after, limit)
	fmt.Printf("processed_versions=%d done=%t next_product=%s next_version=%d\n", processed, done, next.ProductID, next.ContentVersion)
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) {
			return fmt.Errorf("商品规格回填失败，MySQL 错误 %d", mysqlErr.Number)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("商品规格回填等待数据库超时")
		}
		return err
	}
	return nil
}
