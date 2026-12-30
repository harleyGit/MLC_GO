package module

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"MLC_GO/internal/modules/commerce"
	"MLC_GO/internal/modules/iam"
	mall "MLC_GO/internal/modules/product"
	userhandler "MLC_GO/internal/modules/user/handler"
	userjwt "MLC_GO/internal/modules/user/middleware"
	userrepo "MLC_GO/internal/modules/user/repository"
	user "MLC_GO/internal/modules/user/service"
	config "MLC_GO/internal/pkg/config"
	router "MLC_GO/internal/pkg/hg_router"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/pkg/permission"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

// TestHGSimBuyerBrowserHTTPMySQL 用 React 预发布构建、真实签名/JWT、MySQL 和 Redis 验证买家交易。
// 仅允许已授权的独占库；支付分录与关联夹具留作隔离库对账，不删除已提交的账本。
func TestHGSimBuyerBrowserHTTPMySQL(t *testing.T) {
	hgSimBrowserHTTPMySQL(t, false)
}

// TestHGSimStaffBrowserHTTPMySQL 使用真实店铺授权、MFA、运单、售后与结算任务验证运营页面。
func TestHGSimStaffBrowserHTTPMySQL(t *testing.T) {
	hgSimBrowserHTTPMySQL(t, true)
}

func hgSimBrowserHTTPMySQL(t *testing.T, staff bool) {
	t.Helper()
	hgConfig := os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR")
	hgScript, hgBuild := os.Getenv("MLC_SIM_TRADE_BROWSER_TEST"), os.Getenv("MLC_SIM_TRADE_BROWSER_BUILD")
	hgSigning := os.Getenv("VITE_SIGN_SECRET")
	if os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" || hgConfig == "" || hgScript == "" || hgBuild == "" || hgSigning == "" {
		t.Skip("需要隔离 MySQL、Redis、Chrome 和同签名材料的预发布构建")
	}
	if os.Getenv("SERVER_ENV") != "debug" {
		t.Fatal("只允许显式 debug")
	}
	t.Setenv("MLC_CONFIG_DIR", hgConfig)
	if err := config.LoadConfig("debug"); err != nil {
		t.Fatal(err)
	}
	if !staff {
		storage, err := config.GetVideoCommentConfig()
		if err != nil || storage.Storage.Type != "local" {
			t.Fatalf("维护演练要求完整配置及本地对象存储：%v", err)
		}
		if _, _, err := config.GetKafkaConfig(); err != nil {
			t.Fatalf("维护演练要求有效的独占 Kafka 配置：%v", err)
		}
	}
	cfg, err := config.GetMySQLConfig()
	hgRedisAddr := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, split := net.SplitHostPort(hgRedisAddr)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Port == "3306" || split != nil || host != "127.0.0.1" || port == "6379" {
		t.Fatal("拒绝默认或非隔离基础设施")
	}
	db, err := sql.Open("mysql", (&mysql.Config{User: cfg.User, Passwd: cfg.Password, Net: "tcp",
		Addr: net.JoinHostPort(cfg.Host, cfg.Port), DBName: cfg.Database, ParseTime: true, Loc: time.UTC}).FormatDSN())
	if err != nil {
		t.Fatal("隔离 MySQL 不可用")
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(12)
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: hgRedisAddr, DB: 9})
	defer client.Close()
	if err = client.Ping(ctx).Err(); err != nil {
		t.Fatal("隔离 Redis 不可用")
	}
	hgOldRedis, hgOldSecret, hgOldSigning := hgredis.RDB, user.Secret, user.HGRequestSignatureKey
	hgredis.RDB, user.Secret, user.HGRequestSignatureKey = client, []byte(rand.Text()), []byte(hgSigning)
	user.HGConfigureSessionDB(db)
	defer func() {
		hgredis.RDB, user.Secret, user.HGRequestSignatureKey = hgOldRedis, hgOldSecret, hgOldSigning
		user.HGConfigureSessionDB(nil)
	}()
	hgWrite := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	hgDeployment := util.GenerateBusinessID("SIMWEB")
	hgWrite(q.HGSimFixtureRegisterDeploymentSQL, hgDeployment, "debug")
	defer func() {
		clean, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := db.ExecContext(clean, q.HGSimFixtureRemoveDeploymentSQL, hgDeployment); err != nil {
			t.Error(err)
		}
	}()
	store, err := commerce.HGNewSimTradeStore(ctx, db, "sim-web-"+hgDeployment, config.HGTradeSimulationConfig{
		DeploymentID: hgDeployment, Environment: config.EnvDebug, AcceptNew: true,
	})
	if err != nil || store == nil {
		t.Fatalf("模拟仓储未装配：%v", err)
	}
	hgKey := func() string {
		t.Helper()
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(key[:])
	}
	t.Setenv("MLC_IAM_MFA_KEY_HEX", hgKey())
	authority := iam.NewHGService(iam.NewHGRepository(db).WithHGPermissionCache(hgredis.HGNewRedisServiceWithClient(client)))
	pinPepper, addressKey, logisticsKey := hgKey(), hgKey(), hgKey()
	if err = store.HGConfigureSimPIN(client, authority, pinPepper); err != nil {
		t.Fatal(err)
	}
	if err = store.HGConfigureSimAddressKey(addressKey); err != nil {
		t.Fatal(err)
	}
	if err = store.HGConfigureSimLogisticsKey(logisticsKey); err != nil {
		t.Fatal(err)
	}
	buyer, seller := util.GenerateBusinessID("BROWSERBUYER"), util.GenerateBusinessID("BROWSERSELLER")
	password, salt := rand.Text(), rand.Text()
	hgWrite(q.HGCommerceFixtureUserSQL, buyer, buyer, util.HashPassword(password, salt), salt)
	hgWrite(q.HGCommerceFixtureUserSQL, seller, seller, "isolated-catalog-only", "isolated-catalog-only")
	shop, category := util.GenerateBusinessID("BROWSERSHOP"), util.GenerateBusinessID("BROWSERCAT")
	product, sku := util.GenerateBusinessID("BROWSERPROD"), util.GenerateBusinessID("BROWSERSKU")
	hgWrite(q.HGCommerceFixtureMerchantSQL, shop, seller, "隔离浏览器验收店铺")
	hgWrite(q.HGCommerceFixtureCategorySQL, category, "隔离浏览器验收类目")
	hgWrite(q.HGCommerceFixtureProductSQL, product, shop, category)
	hgWrite(q.HGCommerceFixtureVersionSQL, product, "隔离浏览器实物")
	hgWrite(q.HGCommerceFixtureSKUSQL, sku, product)
	hgWrite(q.HGCommerceOfferInsertSQL, product, "BLACK", 599900, nil, false)
	hgWrite(q.HGCommerceFixtureStockSQL, product)
	hgWrite(q.HGCommerceProjectionRefreshSQL, product)
	address := util.GenerateBusinessID("BROWSERADDR")
	hgWrite(q.HGCommerceFixtureAddressSQL, address, buyer, "隔离收件人", "00000000000", "隔离", "test", "test", "本机验收地址")
	// 店主与买家地址独立，浏览器预约应读取店主自己的默认地址。
	hgSellerAddress := util.GenerateBusinessID("BROWSERADDR")
	hgWrite(q.HGCommerceFixtureAddressSQL, hgSellerAddress, seller, "隔离店主", "00000000000", "隔离", "test", "test", "本机验收取件地址")
	hgWrite(q.HGAddressPromoteSQL, seller)

	hgFactor, _, err := authority.HGEnrollOwnMFA(ctx, buyer, password)
	if err != nil {
		t.Fatal("隔离账号无法启用 MFA")
	}
	hgSecret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(hgFactor)
	if err != nil {
		t.Fatal("测试 MFA 密钥格式错误")
	}
	hgStep := time.Now().Unix() / 30
	if err := authority.HGConfirmOwnMFA(ctx, buyer, hgBrowserTOTP(hgSecret, hgStep-1)); err != nil {
		t.Fatal("测试 MFA 无法确认")
	}
	session, err := user.GenerateTokens(ctx, client, buyer, "", "user")
	if err != nil {
		t.Fatal("隔离 JWT 无法签发")
	}

	authorizer := iam.NewHGAssetAuthorizer(authority)
	hgCommerceAuth := hgCommerceAuthorizer{db: db, iam: authority, platform: authorizer}
	service := commerce.HGNewService(commerce.HGNewRepository(db), authorizer)
	commerceHandler := commerce.HGNewHandler(service, commerce.HGNewMediaStore(db, nil)).HGWithSimTrade(store)
	profileHandler := userhandler.NewUserHandler(userhandler.HGUserHandlerDeps{
		HGAddressService: user.HGNewAddressService(userrepo.HGNewAddressRepository(db)),
	})
	mux := http.NewServeMux()
	mux.Handle(router.HGCommerceBasePath+"/", http.StripPrefix(router.HGCommerceBasePath, router.HGNewCommerceRouteGroup(commerceHandler, hgCommerceAuth)))
	mux.Handle(router.UserProfileModuleBasePath+"/addresses", http.StripPrefix(router.UserProfileModuleBasePath, router.NewUserRouteGroup(profileHandler, authorizer)))
	const hgIAMBase = "/api/v1/iam"
	hgIAM := iam.NewHGHandler(authority)
	mux.Handle(hgIAMBase+"/", http.StripPrefix(hgIAMBase, router.NewRouteGroup(
		router.RouteGroupConfig{BasePath: hgIAMBase, Authorizer: authorizer, AuthMiddleware: userjwt.AuthMiddleware},
		[]router.RouteSpec{router.NewRouteSpec("iam", http.MethodGet, hgIAMBase, "/me/access", true, "获取本人授权快照", hgIAM.HGMeAccess)})))
	hgMall := mall.HGNewHandler(mall.HGNewService(mall.HGNewRepository(db), nil))
	mux.Handle(router.HGMallModuleBasePath+"/merchant", http.StripPrefix(router.HGMallModuleBasePath, router.HGNewMallRouteGroup(hgMall, hgCommerceAuth)))
	mux.Handle("/api/", http.NotFoundHandler())
	hgStatic := http.FileServer(http.Dir(hgBuild))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if filepath.Ext(r.URL.Path) != "" {
			hgStatic.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(hgBuild, "index.html"))
	})

	const hgPrefix = router.HGCommerceBasePath + "/simulation"
	var hgHoldReads atomic.Bool
	var hgCreated, hgConfirmations atomic.Int32
	var hgLostPayment atomic.Pointer[string]
	var hgServer *httptest.Server
	var staffSessions hgBrowserStaffSessions
	if staff {
		staffSessions = hgBrowserStaffFixture(t, ctx, db, client, authority, seller, shop)
		mux.HandleFunc("POST /__hg_trade_signed_delivery", func(w http.ResponseWriter, r *http.Request) {
			payment := hgLostPayment.Load() // 仅可为本次成功付款的夹具测试签名回调。
			if payment == nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			err := hgExerciseSimLogisticsHTTP(r.Context(), db, hgServer, *payment, buyer, session.AccessToken, staffSessions.Requester.Token, logisticsKey)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	mux.HandleFunc("GET /__hg_trade_committed", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("operation") {
		case "order":
			if hgCreated.Load() == 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case "payment":
			if hgLostPayment.Load() != nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		w.WriteHeader(http.StatusConflict)
	})
	mux.HandleFunc("POST /__hg_trade_reconnect", func(w http.ResponseWriter, _ *http.Request) {
		hgHoldReads.Store(false)
		w.WriteHeader(http.StatusNoContent)
	})
	hgServer = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if hgHoldReads.Load() && (path == hgPrefix+"/payments/cashier" || path == hgPrefix+"/payments/detail") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodPost || path != hgPrefix+"/orders" && path != hgPrefix+"/payments/confirm" {
			mux.ServeHTTP(w, r)
			return
		}
		hgBuffer := httptest.NewRecorder()
		mux.ServeHTTP(hgBuffer, r)
		if path == hgPrefix+"/orders" && hgBuffer.Code == http.StatusOK && hgCreated.Add(1) == 1 {
			hgDropBrowserResult(w, hgBuffer)
			return
		}
		if path == hgPrefix+"/payments/confirm" {
			hgConfirmations.Add(1)
			if hgBuffer.Code == http.StatusOK && hgLostPayment.Load() == nil {
				var reply struct {
					Data struct {
						ID string `json:"paymentId"` // v2 响应的权威支付单 ID。
					} `json:"data"` // 只提取业务标识，不记录任何请求凭证。
				}
				if json.Unmarshal(hgBuffer.Body.Bytes(), &reply) == nil && reply.Data.ID != "" {
					hgLostPayment.Store(&reply.Data.ID)
					hgHoldReads.Store(true)
					hgDropBrowserResult(w, hgBuffer)
					return
				}
			}
		}
		for key, values := range hgBuffer.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(hgBuffer.Code)
		_, _ = w.Write(hgBuffer.Body.Bytes())
	}))
	hgServer.Start()
	defer hgServer.Close()

	hgInputs := map[string]any{"origin": hgServer.URL, "product": product, "sku": sku, "buyer": buyer,
		"token": session.AccessToken, "password": password, "mfa": hgBrowserTOTP(hgSecret, time.Now().Unix()/30), "pin": "314159"}
	hgTicket := util.GenerateBusinessID("SIMWEBTICKET")
	if staff {
		hgInputs["staff"] = staffSessions
		hgInputs["ticket"] = hgTicket
		hgPickup, hgSettle := commerce.HGStartSimPickupWorker(store), commerce.HGStartSimSettlementWorker(store)
		defer hgPickup.Close()
		defer hgSettle.Close()
	}
	hgScenario, err := json.Marshal(hgInputs)
	if err != nil {
		t.Fatal("无法传递本次隔离浏览器上下文")
	}
	hgWeb := exec.CommandContext(ctx, "node", hgScript, hgBuild)
	hgWeb.Env = append(os.Environ(), "MLC_SIM_TRADE_BUYER_SCENARIO="+string(hgScenario))
	if output, err := hgWeb.CombinedOutput(); err != nil {
		t.Fatalf("浏览器买家验证失败（成功建单 %d 次，付款命令 %d 次，已丢弃成功付款响应 %t）：%v\n%s",
			hgCreated.Load(), hgConfirmations.Load(), hgLostPayment.Load() != nil, err, output)
	} else {
		t.Log(string(output))
	}
	hgPayment := hgLostPayment.Load()
	if hgCreated.Load() != 1 || hgConfirmations.Load() != 2 || hgPayment == nil {
		t.Fatalf("应有一次建单、一次错误 PIN 和一次成功付款：建单 %d，付款确认 %d", hgCreated.Load(), hgConfirmations.Load())
	}
	card, err := store.HGSimCard(ctx, buyer)
	hgBalance := int64(4400100)
	if staff {
		hgBalance += 1000 // 唯一独立审批完成的模拟增量。
	}
	if err != nil || card.BalanceMinor != hgBalance {
		t.Fatalf("扣款后余额不符：%v，%d 分", err, card.BalanceMinor)
	}
	var count, total, available, reserved, sold int64
	if err = db.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, *hgPayment).Scan(&count, &total); err != nil || count != 2 || total != 0 {
		t.Fatalf("预期一次复式扣款，共两条净额为零的分录：%d / %d，%v", count, total, err)
	}
	if err = db.QueryRowContext(ctx, q.HGCommerceFixtureStockReadSQL, product).Scan(&available, &reserved, &sold); err != nil ||
		available != 9 || reserved != 0 || sold != 1 {
		t.Fatalf("成交库存不符：%d/%d/%d，%v", available, reserved, sold, err)
	}
	if staff {
		hgVerifyBrowserSettlement(t, ctx, db, *hgPayment, buyer)
		return
	}
	actors := hgBrowserStaffFixture(t, ctx, db, client, authority, seller, shop)
	t.Setenv("MLC_TRADE_SIMULATION_ID", hgDeployment)
	t.Setenv("MLC_TRADE_PIN_PEPPER_HEX", pinPepper)
	t.Setenv("MLC_TRADE_ADDRESS_KEY_HEX", addressKey)
	t.Setenv("MLC_TRADE_LOGISTICS_KEY_HEX", logisticsKey)
	hgExerciseSimMaintenanceHTTP(t, ctx, db, client, hgBrowserMaintenanceFixture{
		buyer: buyer, buyerJWT: session.AccessToken, sellerJWT: actors.Seller, opsJWT: actors.Approver.Token,
		payment: *hgPayment, shop: shop, product: product, sku: sku, address: address, card: card.ID,
	})
}

type hgBrowserOpsSession struct {
	Token    string `json:"token"`    // 本次隔离运营 JWT，测试过程结束即失效。
	Password string `json:"password"` // 一次性隔离主体的登录密码。
	Seed     string `json:"seed"`     // 浏览器验收时在测试进程生成 TOTP 的临时种子，不写入仓库。
}

type hgBrowserStaffSessions struct {
	Seller    string              `json:"seller"`    // 获本店作用域授权的已审核店主 JWT。
	Requester hgBrowserOpsSession `json:"requester"` // 发起人及本次签名物流验收身份。
	Approver  hgBrowserOpsSession `json:"approver"`  // 另一位独立审批人。
}

// hgBrowserStaffFixture 注册活动的店主和不同的运营账号，模拟资金操作仍走实际 IAM 与当前 TOTP。
func hgBrowserStaffFixture(t *testing.T, ctx context.Context, db *sql.DB, client *redis.Client, authority *iam.HGService, seller, shop string) hgBrowserStaffSessions {
	t.Helper()
	hgWrite := func(query string, args ...any) sql.Result {
		t.Helper()
		result, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	hgBind := func(actor, scope, resource string, codes ...permission.HGPermission) {
		t.Helper()
		role := strings.ToLower(util.GenerateBusinessID("sim_web_role"))
		created := hgWrite(q.HGSimFixtureBankRoleSQL, role)
		id, err := created.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		for _, code := range codes {
			hgWrite(q.HGInsertIAMRolePermission, id, code)
		}
		hgWrite(q.HGInsertIAMBinding, actor, id, scope, resource, nil, role)
		t.Cleanup(func() {
			clean, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminGrantSQL, actor, role); err != nil {
				t.Error(err)
			}
			if _, err := db.ExecContext(clean, q.HGDeleteIAMRolePermissions, id); err != nil {
				t.Error(err)
			}
		})
	}
	// 用真实 shop 授权验证前端没有把店铺权限错当成必须全局授权。
	hgBind(seller, "shop", shop, permission.HGMallOrderRead, permission.HGMallOrderShip, permission.HGSimTradeAfterSaleReview)
	hgIssue := func(actor string) string {
		t.Helper()
		session, err := user.GenerateTokens(ctx, client, actor, "", "user")
		if err != nil {
			t.Fatal("隔离员工会话无法签发")
		}
		return session.AccessToken
	}
	hgAdmin := func(codes ...permission.HGPermission) hgBrowserOpsSession {
		t.Helper()
		actor, password, salt := util.GenerateBusinessID("SIMWEBOPS"), rand.Text(), rand.Text()
		mobile := "SWB" + actor[len(actor)-8:] // 仅本次隔离管理员记录用的唯一占位。
		hgWrite(q.HGCommerceFixtureUserSQL, actor, actor, util.HashPassword(password, salt), salt)
		hgWrite(q.HGCommerceFixtureAdminSQL, actor, mobile)
		t.Cleanup(func() {
			clean, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminGrantSQL, actor, actor); err != nil {
				t.Error(err)
			}
			if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminSQL, actor, mobile); err != nil {
				t.Error(err)
			}
		})
		hgBind(actor, "global", "", codes...)
		hgWrite(q.HGCommerceFixtureAdminGrantSQL, actor, actor)
		factor, _, err := authority.HGEnrollOwnMFA(ctx, actor, password)
		if err != nil {
			t.Fatal("隔离运营无法启用 MFA")
		}
		seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(factor)
		if err != nil || authority.HGConfirmOwnMFA(ctx, actor, hgBrowserTOTP(seed, time.Now().Unix()/30-1)) != nil {
			t.Fatal("隔离运营 MFA 无法确认")
		}
		return hgBrowserOpsSession{Token: hgIssue(actor), Password: password, Seed: hex.EncodeToString(seed)}
	}
	return hgBrowserStaffSessions{Seller: hgIssue(seller),
		Requester: hgAdmin(permission.HGSimBankRead, permission.HGSimBankAdjustRequest, permission.HGSimBankAdjustApprove,
			permission.HGSimTradeCarrierWrite, permission.HGSimTradeOpsRead),
		Approver: hgAdmin(permission.HGSimBankRead, permission.HGSimBankAdjustApprove, permission.HGSimTradeOpsRead)}
}

// hgVerifyBrowserSettlement 从支付对应订单点查结算分录及账户，不以内存页面状态代替守恒校验。
func hgVerifyBrowserSettlement(t *testing.T, ctx context.Context, db *sql.DB, payment, buyer string) {
	t.Helper()
	order, err := hgBrowserPaidOrder(ctx, db, payment, buyer)
	if err != nil {
		t.Fatal(err)
	}
	var settlement, shop, phase string
	var gross, refund, net int64
	var due time.Time
	var settled sql.NullTime
	if err := db.QueryRowContext(ctx, q.HGSimSettlementReadSQL, order).
		Scan(&settlement, &order, &shop, &gross, &refund, &net, &phase, &due, &settled); err != nil || phase != "SETTLED" || !settled.Valid {
		t.Fatalf("已确认订单没有权威结算：%s %v", phase, err)
	}
	var escrow, balance, transferred, entries, sum int64
	if err := db.QueryRowContext(ctx, q.HGSimFixtureSettlementLedgerSQL, settlement).
		Scan(&escrow, &balance, &transferred, &entries, &sum); err != nil ||
		escrow != 0 || balance != 599900 || transferred != 599900 || entries != 2 || sum != 0 {
		t.Fatalf("结算担保/店铺/金额/分录数/分录净额 %d/%d/%d/%d/%d：%v", escrow, balance, transferred, entries, sum, err)
	}
}

// hgDropBrowserResult 在成功 COMMIT 后截断 HTTP 正文，让客户端看到实际传输失败。
// 先发送响应头防止浏览器把空闲连接关闭当作传输尚未开始并透明重试。
func hgDropBrowserResult(w http.ResponseWriter, complete *httptest.ResponseRecorder) {
	w.Header().Set("Content-Type", complete.Header().Get("Content-Type"))
	w.Header().Set("Content-Length", fmt.Sprint(complete.Body.Len()))
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{"))
	http.NewResponseController(w).Flush()
}

// hgBrowserTOTP 为新建隔离主体生成指定时间步的一次性动态码，服务端仍按现有 IAM 校验。
func hgBrowserTOTP(key []byte, counter int64) string {
	var step [8]byte
	binary.BigEndian.PutUint64(step[:], uint64(counter))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(step[:])
	hash := mac.Sum(nil)
	offset := int(hash[len(hash)-1] & 15)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(hash[offset:offset+4])&0x7fffffff)%1000000)
}
