package module

import (
	module "MLC_GO/internal/handler"
	"MLC_GO/internal/modules/commerce"
	iam "MLC_GO/internal/modules/iam"
	memberhgsvc "MLC_GO/internal/modules/membership/service"
	config "MLC_GO/internal/pkg/config"
	router "MLC_GO/internal/pkg/hg_router"
	mysql "MLC_GO/internal/pkg/mysql"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	upload "MLC_GO/internal/pkg/upload"
	"context"
	"net/http"
	"os"
	"time"
)

// HGModule 是独立生产 CNY 商品模块；debug 订单仍不接旧沙箱及真实支付。
type HGModule struct {
	handler    *commerce.HGHandler      // 商品 HTTP 处理器。
	authorizer router.HGRouteAuthorizer // 复用 IAM 审核与商家角色权限。
}

func (m *HGModule) Name() string     { return "commerce" }
func (m *HGModule) BasePath() string { return router.HGCommerceBasePath }
func (m *HGModule) Handler() http.Handler {
	return router.HGNewCommerceRouteGroup(m.handler, m.authorizer)
}

// HGRegisterModules 使用现有 MySQL 和对象存储，不自动迁移。
// 正式渠道与模拟部署互斥；返回服务供主程序托管对应的后台任务，普通环境不启动交易任务。
func HGRegisterModules(manager *mysql.HGSQLManager, redis *hgredis.RedisService, adapters ...commerce.HGFormalCheckoutConfig) (*commerce.HGFormalCheckout, *commerce.HGSimTradeStore) {
	if manager == nil {
		panic("人民币商品模块需要数据库管理器")
	}
	cfg, err := config.GetVideoCommentConfig()
	if err != nil {
		panic(err)
	}
	storage := upload.DefaultConfig()
	storage.MaxFileSize = 10 << 20 // 旧商品和类目上传仍在各自入口限制 5 MiB。
	storage.AllowedTypes = []string{upload.ImageTypeJPG, upload.ImageTypeJPEG, upload.ImageTypePNG, upload.ImageTypeWebP}
	if cfg.Storage.Type == "s3" {
		storage.StorageType = "s3"
		storage.S3Config = &upload.S3Config{Endpoint: cfg.Storage.Endpoint, Region: cfg.Storage.Region, BucketName: cfg.Storage.Bucket, AccessKeyID: cfg.Storage.AccessKeyID, SecretAccessKey: cfg.Storage.SecretAccessKey, CDNBaseURL: cfg.Storage.CDNBaseURL, RequestTimeout: cfg.Storage.RequestTimeout}
	} else {
		storage.BaseURL = "http://localhost:8080"
	}
	uploader, err := upload.NewUploaderStrict(storage)
	if err != nil {
		panic(err)
	}
	db := manager.GetSQLDB()
	if config.IsCommerceDebugTradingEnabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var version uint64
		var dirty bool
		if err := db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || version < 98 || dirty {
			panic("人民币商品 debug 交易要求完成 000098 且 migration dirty=false")
		}
		if len(os.Getenv("MLC_COMMERCE_SIMULATED_WEBHOOK_KEY")) < 32 {
			panic("人民币商品 debug 模拟渠道要求独立的高熵回调密钥")
		}
	}
	iamService := iam.NewHGService(iam.NewHGRepository(db))
	checker := iam.NewHGAssetAuthorizer(iamService)
	repo := commerce.HGNewRepository(db)
	eventConfig, _, eventErr := config.GetKafkaConfig()
	if eventErr != nil {
		panic(eventErr)
	}
	if eventConfig.Business.Consumers.CommerceCatalog.Enabled {
		repo.HGWithCatalogOutbox(eventConfig.Business.Topics[0])
	}
	simulationConfig, err := config.HGLoadTradeSimulationConfig()
	if err != nil {
		panic(err)
	}
	var simulation *commerce.HGSimTradeStore
	if simulationConfig.Isolated() {
		if len(adapters) != 0 {
			panic("独立模拟交易部署禁止装配正式收款渠道")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		simulation, err = commerce.HGNewSimTradeStore(ctx, manager.HGSimulationDB(), eventConfig.Business.Topics[0], simulationConfig)
		cancel()
		if err != nil {
			panic(err)
		}
		if err := simulation.HGConfigureMembershipGrowth(config.HGMembershipEnabled(), eventConfig.Business.Topics[0]); err != nil {
			panic(err)
		}
		if config.HGMembershipEnabled() {
			simulation.HGConfigureMembershipSubscription(memberhgsvc.HGNewSubscriptionService(manager.HGSimulationDB(), eventConfig.Business.Topics[0]))
		}
		pinAuthority := iam.NewHGService(iam.NewHGRepository(db).WithHGPermissionCache(redis))
		if err = simulation.HGConfigureSimPIN(redis.Client(), pinAuthority, os.Getenv("MLC_TRADE_PIN_PEPPER_HEX")); err != nil {
			panic(err)
		}
		if err = simulation.HGConfigureSimAddressKey(os.Getenv("MLC_TRADE_ADDRESS_KEY_HEX")); err != nil {
			panic(err)
		}
		if err = simulation.HGConfigureSimLogisticsKey(os.Getenv("MLC_TRADE_LOGISTICS_KEY_HEX")); err != nil {
			panic(err)
		}
		if err = simulation.HGConfigureSimReceiptPolicy(os.Getenv("MLC_TRADE_AUTO_CONFIRM_SECONDS"), os.Getenv("MLC_TRADE_SETTLEMENT_DELAY_SECONDS")); err != nil {
			panic(err)
		}
	}
	var formal *commerce.HGFormalCheckout
	if len(adapters) > 0 && config.IsCommerceFormalEnvironment() {
		if len(adapters) != 1 {
			panic("人民币商品只允许装配一个正式支付适配器")
		}
		formal, err = commerce.HGNewFormalCheckout(db, eventConfig.Business.Topics[0], adapters[0])
		if err != nil {
			panic(err)
		}
		if formal != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var version uint64
			var dirty bool
			if err := db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || version < 98 || dirty {
				panic("正式人民币交易要求完成 000098 且 migration dirty=false")
			}
		}
	}
	service := commerce.HGNewService(repo, checker).HGWithCatalogCache(redis)
	handler := commerce.HGNewHandler(service, commerce.HGNewMediaStore(db, uploader)).
		HGWithOrderStore(commerce.HGNewOrderStore(db)).HGWithFormalCheckout(formal).HGWithSimTrade(simulation)
	module.RegisterModule(&HGModule{handler: handler, authorizer: hgCommerceAuthorizer{db: db, iam: iamService, platform: checker}})
	return formal, simulation
}
