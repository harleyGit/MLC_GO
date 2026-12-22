package HGRouterPackage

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
	"sync/atomic"
	"testing"
	"time"

	"MLC_GO/internal/modules/commerce"
	"MLC_GO/internal/modules/iam"
	userhandler "MLC_GO/internal/modules/user/handler"
	userrepo "MLC_GO/internal/modules/user/repository"
	user "MLC_GO/internal/modules/user/service"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

// TestHGSimBuyerBrowserHTTPMySQL 用 React 预发布构建、真实签名/JWT、MySQL 和 Redis 验证买家交易。
// 仅允许已授权的独占库；支付分录与关联夹具留作隔离库对账，不删除已提交的账本。
func TestHGSimBuyerBrowserHTTPMySQL(t *testing.T) {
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
	defer db.Close()
	db.SetMaxOpenConns(12)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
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
	if err = store.HGConfigureSimPIN(client, authority, hgKey()); err != nil {
		t.Fatal(err)
	}
	if err = store.HGConfigureSimAddressKey(hgKey()); err != nil {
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
	hgWrite(q.HGCommerceFixtureAddressSQL, util.GenerateBusinessID("BROWSERADDR"), buyer, "隔离收件人", "00000000000", "隔离", "test", "test", "本机验收地址")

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
	service := commerce.HGNewService(commerce.HGNewRepository(db), authorizer)
	commerceHandler := commerce.HGNewHandler(service, commerce.HGNewMediaStore(db, nil)).HGWithSimTrade(store)
	profileHandler := userhandler.NewUserHandler(userhandler.HGUserHandlerDeps{
		HGAddressService: user.HGNewAddressService(userrepo.HGNewAddressRepository(db)),
	})
	mux := http.NewServeMux()
	mux.Handle(HGCommerceBasePath+"/", http.StripPrefix(HGCommerceBasePath, HGNewCommerceRouteGroup(commerceHandler, authorizer)))
	mux.Handle(UserProfileModuleBasePath+"/addresses", http.StripPrefix(UserProfileModuleBasePath, NewUserRouteGroup(profileHandler, authorizer)))
	mux.Handle("/api/", http.NotFoundHandler())
	hgStatic := http.FileServer(http.Dir(hgBuild))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if filepath.Ext(r.URL.Path) != "" {
			hgStatic.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(hgBuild, "index.html"))
	})

	const hgPrefix = HGCommerceBasePath + "/simulation"
	var hgHoldReads atomic.Bool
	var hgCreated, hgConfirmations atomic.Int32
	var hgLostPayment atomic.Pointer[string]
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
	hgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defer hgServer.Close()

	hgScenario, err := json.Marshal(map[string]string{"origin": hgServer.URL, "product": product, "sku": sku,
		"token": session.AccessToken, "password": password, "mfa": hgBrowserTOTP(hgSecret, time.Now().Unix()/30), "pin": "314159"})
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
	if err != nil || card.BalanceMinor != 4400100 {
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
