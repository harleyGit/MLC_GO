// 独立可信调度器：可接触短期 MySQL/SeaweedFS 凭据，运算引擎不得继承它们。
package main

import (
	scan "MLC_GO/internal/modules/document_scan"
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := hgScanRun(ctx); err != nil {
		log.Print(err.Error()) // hgScanRun 只返回不含连接串、私有数据或底层异常的固定安全文案。
		os.Exit(1)
	}
}

func hgScanRun(ctx context.Context) error {
	cfg, err := mysql.ParseDSN(os.Getenv("MLC_SCAN_DB_DSN"))
	if err != nil || cfg.DBName == "" || (cfg.Net != "unix" && cfg.TLSConfig != "true") {
		return errors.New("扫描调度器需要独立的 MySQL DSN；TCP 模式须启用可信 TLS")
	}
	cfg.ParseTime, cfg.Loc = true, time.UTC
	cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = 4*time.Second, 5*time.Second, 5*time.Second
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return errors.New("扫描调度器数据库设置无效")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(3 * time.Minute)
	defer db.Close()
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = db.PingContext(probe)
	cancel()
	if err != nil {
		return errors.New("扫描调度器无法连接数据库")
	}
	service, err := scan.HGNewConfiguredScanService(db)
	if err != nil {
		return errors.New("扫描调度器未能初始化私有存储")
	}
	var sandbox scan.HGScanSandbox
	if os.Getenv("MLC_SCAN_MAINTENANCE_ONLY") != "true" {
		sandbox, err = scan.HGNewScanDockerSandbox(os.Getenv("MLC_SCAN_DOCKER_SOCKET"), os.Getenv("MLC_SCAN_ENGINE_IMAGE"))
		if err != nil {
			return err
		}
	}
	if err := service.HGRunScanDispatcher(ctx, sandbox, os.Getenv("MLC_SCAN_SCRATCH_DIR")); err != nil {
		return errors.New("扫描调度器不能启动：请检查迁移、沙箱镜像、OCR 组件和私有暂存目录")
	}
	return nil
}
