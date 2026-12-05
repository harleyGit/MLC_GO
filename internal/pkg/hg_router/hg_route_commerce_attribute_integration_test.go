package HGRouterPackage

import (
	"MLC_GO/internal/modules/commerce"
	"MLC_GO/internal/modules/iam"
	user "MLC_GO/internal/modules/user/service"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
)

// TestHGCommerceAttributeHTTPMySQL 走真实 JWT、签名、IAM、路由绑定、Redis 会话与 MySQL CRUD。
// 必须显式指定独立本机 debug 配置；可附加 Chrome 验收脚本，正常 Go 测试不启动临时浏览器。
func TestHGCommerceAttributeHTTPMySQL(t *testing.T) {
	if os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" || os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR") == "" || os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR") == "" {
		t.Skip("需要隔离 MySQL 和 Redis")
	}
	if os.Getenv("SERVER_ENV") != "debug" {
		t.Fatal("只允许显式 debug")
	}
	t.Setenv("MLC_CONFIG_DIR", os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR"))
	if err := config.LoadConfig("debug"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.GetMySQLConfig()
	redisAddr := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	redisHost, redisPort, parseErr := net.SplitHostPort(redisAddr)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Port == "3306" || parseErr != nil || redisHost != "127.0.0.1" || redisPort == "6379" {
		t.Fatal("拒绝默认或非隔离基础设施")
	}
	db, err := sql.Open("mysql", (&mysql.Config{User: cfg.User, Passwd: cfg.Password, Net: "tcp",
		Addr: net.JoinHostPort(cfg.Host, cfg.Port), DBName: cfg.Database, ParseTime: true, Loc: time.UTC}).FormatDSN())
	if err != nil {
		t.Fatal("隔离 MySQL 未就绪")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var version uint64
	var dirty bool
	if err = db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || version < 102 || dirty {
		t.Fatalf("隔离库迁移未就绪：%d %t", version, dirty)
	}
	client := redis.NewClient(&redis.Options{Addr: redisAddr, DB: 9})
	defer client.Close()
	if err = client.Ping(ctx).Err(); err != nil {
		t.Fatal("隔离 Redis 未就绪")
	}
	oldRedis, oldSecret, oldSign := hgredis.RDB, user.Secret, user.HGRequestSignatureKey
	hgredis.RDB, user.Secret, user.HGRequestSignatureKey = client, []byte(util.GenerateBusinessID("FIXTUREJWT")), []byte(util.GenerateBusinessID("FIXTUREHMAC"))
	user.HGConfigureSessionDB(db)
	defer func() {
		hgredis.RDB, user.Secret, user.HGRequestSignatureKey = oldRedis, oldSecret, oldSign
		user.HGConfigureSessionDB(nil)
	}()
	admin, buyer := util.GenerateBusinessID("ATTR_HTTP_ADMIN"), util.GenerateBusinessID("ATTR_HTTP_BUYER")
	code := "e2e_" + strings.ToLower(util.GenerateULID())
	webCode := "web_" + strings.ToLower(util.GenerateULID())
	var revoke []func(context.Context) error // 只清理本次签发的会话，不清空 Redis DB。
	defer func() {
		clean, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, session := range revoke {
			if err := session(clean); err != nil {
				t.Error("隔离会话撤销失败")
			}
		}
		remove := func(query string, args ...any) {
			if _, err := db.ExecContext(clean, query, args...); err != nil {
				t.Error(err)
			}
		}
		for _, fixtureCode := range []string{code, webCode} {
			var id string
			if db.QueryRowContext(clean, q.HGCommerceFixtureAttributeIDSQL, fixtureCode).Scan(&id) == nil {
				remove(q.HGCommerceFixtureRemoveAdminAuditSQL, admin, id)
				remove(q.HGCommerceFixtureRemoveAttributeOptionsSQL, id)
				remove(q.HGCommerceFixtureRemoveAttributeSQL, id)
			}
		}
		remove(q.HGCommerceFixtureRemoveAdminGrantSQL, admin, admin)
		remove(q.HGCommerceFixtureRemoveAdminSQL, admin, admin)
		remove(q.HGCommerceFixtureRemoveUserSQL, admin)
		remove(q.HGCommerceFixtureRemoveUserSQL, buyer)
	}()
	write := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	write(q.HGCommerceFixtureUserSQL, admin, admin, "fixture-not-a-password", "fixture-only")
	write(q.HGCommerceFixtureUserSQL, buyer, buyer, "fixture-not-a-password", "fixture-only")
	write(q.HGCommerceFixtureAdminSQL, admin, admin)
	write(q.HGCommerceFixtureAdminGrantSQL, admin, admin)
	issue := func(id string) string {
		t.Helper()
		session, err := user.GenerateTokens(ctx, client, id, "", "user")
		if err != nil {
			t.Fatal("本次隔离会话签发失败")
		}
		var claims user.HGClaims
		// 这里只为定位刚由本测试进程签发的会话，认证仍由实际 HTTP 中间件验证。
		if _, _, err = jwt.NewParser().ParseUnverified(session.AccessToken, &claims); err != nil || claims.SessionID == "" {
			t.Fatal("缺少待清理的隔离会话")
		}
		revoke = append(revoke, func(clean context.Context) error {
			return user.HGRevokeAuthSession(clean, client, id, claims.SessionID)
		})
		return session.AccessToken
	}
	adminToken, buyerToken := issue(admin), issue(buyer)
	iamService := iam.NewHGService(iam.NewHGRepository(db))
	authorizer := iam.NewHGAssetAuthorizer(iamService)
	service := commerce.HGNewService(commerce.HGNewRepository(db), authorizer)
	mux := http.NewServeMux()
	mux.Handle(HGCommerceBasePath+"/", http.StripPrefix(HGCommerceBasePath,
		HGNewCommerceRouteGroup(commerce.HGNewHandler(service, commerce.HGNewMediaStore(db, nil)), authorizer)))
	server := httptest.NewServer(mux)
	defer server.Close()
	call := func(method, path, token string, body any, status int) json.RawMessage {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+HGCommerceBasePath+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		signHeaders := hgSignedPermissionRequest(t, method, path, "").Header
		req.Header = signHeaders.Clone()
		req.Header.Set("X-Request-ID", util.GenerateBusinessID("ATTRHTTP"))
		req.Header.Set("Authorization", "Bearer "+token)
		hash := sha256.Sum256(raw)
		sign := []string{method, strings.TrimPrefix(req.URL.Path, HGCommerceBasePath), req.Header.Get("X-Timestamp"), req.Header.Get("X-Request-ID"),
			req.Header.Get("X-Device-ID"), req.Header.Get("X-Client-Type"), req.Header.Get("X-Client-Version"), req.Header.Get("X-API-Version"),
			req.Header.Get("X-Language"), hex.EncodeToString(hash[:]), req.Header.Get("Authorization")}
		mac := hmac.New(sha256.New, user.HGRequestSignatureKey)
		_, _ = mac.Write([]byte(strings.Join(sign, "\n")))
		req.Header.Set("X-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s 返回 %d 期望 %d：%s", method, path, res.StatusCode, status, data)
		}
		var value struct {
			Result json.RawMessage `json:"result"` // 商城统一响应体的业务结果。
		}
		if err = json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		return value.Result
	}
	const path = "/admin/attributes"
	call(http.MethodGet, path, buyerToken, nil, http.StatusForbidden)
	call(http.MethodPost, path, buyerToken, nil, http.StatusForbidden)
	body := commerce.HGAttributeLibraryItem{Code: code, Name: "鉴权验收属性", GroupCode: "general", DataType: "string", DefaultValues: []string{"可编辑默认"}, Enabled: true}
	var created commerce.HGAttributeLibraryItem
	if err = json.Unmarshal(call(http.MethodPost, path, adminToken, body, http.StatusOK), &created); err != nil || created.ID == "" {
		t.Fatalf("管理员未能正常创建公共属性：%v", err)
	}
	var detail commerce.HGAttributeLibraryItem
	if err = json.Unmarshal(call(http.MethodGet, path+"/detail?attributeId="+created.ID, adminToken, nil, http.StatusOK), &detail); err != nil ||
		len(detail.DefaultValues) != 1 || detail.DefaultValues[0] != "可编辑默认" {
		t.Fatalf("编辑回填未返回真实默认值：%v", err)
	}
	detail.Name = "编辑验收属性"
	call(http.MethodPost, path+"/edit", adminToken, detail, http.StatusOK)
	call(http.MethodPost, path+"/delete", adminToken, map[string]any{"attributeId": created.ID, "version": 1}, http.StatusConflict)
	call(http.MethodPost, path+"/delete", adminToken, map[string]any{"attributeId": created.ID, "version": 2}, http.StatusOK)
	var page commerce.HGAttributeLibraryPage
	if err = json.Unmarshal(call(http.MethodGet, path+"?keyword="+code, adminToken, nil, http.StatusOK), &page); err != nil ||
		len(page.List) != 1 || page.List[0].Enabled || page.List[0].Name != "编辑验收属性" {
		t.Fatalf("停用后的属性状态不正确：%v", err)
	}
	if script := os.Getenv("MLC_COMMERCE_TEST_WEB_SCRIPT"); script != "" {
		seller := util.GenerateBusinessID("ATTR_HTTP_SELLER")
		fixture := hgNewCommerceWebFixture(t, ctx, db, service, admin, seller)
		defer fixture.cleanup()
		sellerToken := issue(seller)
		snapshot, err := iamService.AccessSnapshot(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		view, _ := json.Marshal(snapshot)
		scenario, _ := json.Marshal(fixture.config)
		web := exec.CommandContext(ctx, "node", script)
		web.Env = append(os.Environ(), "MLC_ATTRIBUTE_TEST_API="+server.URL, "MLC_ATTRIBUTE_TEST_TOKEN="+adminToken,
			"MLC_ATTRIBUTE_TEST_CODE="+webCode, "MLC_ATTRIBUTE_TEST_VIEW="+string(view), "VITE_SIGN_SECRET="+string(user.HGRequestSignatureKey),
			"MLC_ATTRIBUTE_TEST_SCENARIO="+string(scenario), "MLC_ATTRIBUTE_TEST_SELLER="+sellerToken, "MLC_ATTRIBUTE_TEST_BUYER="+buyerToken)
		if output, err := web.CombinedOutput(); err != nil {
			t.Fatalf("浏览器验收失败：%v\n%s", err, output)
		} else {
			t.Log(string(output))
		}
	}
}

// hgCommerceWebFixture 用真实发布服务布置历史模板和两种 SKU 组合，浏览器不需要伪造商品 API。
type hgCommerceWebFixture struct {
	config  map[string]string // 页面初始上下文，只含本次类目、店铺及用于断言的业务 ID。
	cleanup func()            // 仅清理本次非默认 debug 库的随机夹具。
}

func hgNewCommerceWebFixture(t *testing.T, ctx context.Context, db *sql.DB, service *commerce.HGService, admin, seller string) hgCommerceWebFixture {
	t.Helper()
	category, shop := util.GenerateBusinessID("WEB_CAT"), util.GenerateBusinessID("WEB_SHOP")
	const categoryName = "隔离商品属性验收类目"
	const matchedTitle = "命中同一款规格的验收商品"
	const splitTitle = "跨两款规格的验收商品"
	keys := []string{util.GenerateBusinessID("WEB_DRAFT"), util.GenerateBusinessID("WEB_DRAFT")}
	images := []string{"/attribute-test/" + keys[0] + ".png", "/attribute-test/" + keys[1] + ".png"}

	cleaned := false
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		remove := func(query string, args ...any) {
			if _, err := db.ExecContext(clean, query, args...); err != nil {
				t.Error(err)
			}
		}
		for i, key := range keys {
			var product string
			if err := db.QueryRowContext(clean, q.HGCommerceFixtureFindDraftSQL, shop, key).Scan(&product); err == nil {
				for _, query := range []string{q.HGCommerceFixtureRemoveOfferSQL, q.HGCommerceFixtureRemoveProjectionSQL,
					q.HGCommerceFixtureRemoveStockByProductSQL, q.HGCommerceFixtureRemoveSKUSQL, q.HGCommerceFixtureRemoveIdentitySQL,
					q.HGCommerceFixtureRemoveVersionSQL, q.HGCommerceFixtureRemoveProductSQL} {
					remove(query, product)
				}
				remove(q.HGCommerceFixtureRemovePublishKeySQL, shop, key)
			} else if err != sql.ErrNoRows {
				t.Error(err)
			}
			remove(q.HGCommerceFixtureRemoveMediaSQL, seller, images[i])
		}
		remove(q.HGCommerceFixtureRemoveTemplateSQL, category)
		remove(q.HGCommerceFixtureRemoveAdminAuditSQL, admin, category)
		remove(q.HGCommerceFixtureRemoveAdminAuditSQL, admin, shop)
		remove(q.HGCommerceFixtureRemoveCategorySQL, category)
		remove(q.HGCommerceFixtureRemoveMerchantSQL, shop)
		remove(q.HGCommerceFixtureRemoveUserSQL, seller)
	}
	// 若布置夹具中途失败，也要在返回调用方前清理。
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	write := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	write(q.HGCommerceFixtureUserSQL, seller, seller, "fixture-not-a-password", "fixture-only")
	write(q.HGCommerceFixtureMerchantSQL, shop, seller, "隔离商城店铺")
	if _, err := service.HGCreateCategory(ctx, admin, commerce.HGCategoryRequest{CategoryID: category, Name: categoryName}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.HGShopCategoryPolicy(ctx, admin, commerce.HGShopCategoryPolicy{MerchantID: shop, CategoryIDs: []string{category}}, true); err != nil {
		t.Fatal(err)
	}
	brandDefaults := []string{"历史模板默认品牌"}
	template, err := service.HGWriteTemplate(ctx, admin, commerce.HGTemplateWrite{CategoryID: category, ProductType: commerce.HGPhysical, ExpectedVersion: 1,
		Rules: &commerce.HGCategoryRules{Bindings: []commerce.HGTemplateBinding{
			{Rule: commerce.HGAttributeDefinition{ID: "brand", Kind: "basic", Required: true}, Defaults: &brandDefaults},
			{Rule: commerce.HGAttributeDefinition{ID: "color", Kind: "sale", Required: true, Filterable: true, MaxValues: 2}, OptionPolicy: "whitelist", OptionIDs: []string{"black", "white"}},
			{Rule: commerce.HGAttributeDefinition{ID: "size", Kind: "sale", Required: true, Filterable: true, MaxValues: 2}, OptionPolicy: "whitelist", OptionIDs: []string{"m", "l"}},
		}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.HGWriteTemplate(ctx, admin, commerce.HGTemplateWrite{CategoryID: category, ProductType: commerce.HGPhysical, ExpectedVersion: template.Version}, true); err != nil {
		t.Fatal(err)
	}
	sku := func(color, size string, price int64) commerce.HGSKUInput {
		return commerce.HGSKUInput{PriceCent: price, InitialStock: 3, SpecPairs: []commerce.HGSpecPair{
			{AttributeID: "color", ValueID: color}, {AttributeID: "size", ValueID: size},
		}}
	}
	var expectedSKU string
	for i, title := range []string{matchedTitle, splitTitle} {
		write(q.HGCommerceFixtureMediaSQL, seller, images[i], keys[i])
		skus := []commerce.HGSKUInput{sku("black", "l", 1999)}
		if i != 0 {
			skus = []commerce.HGSKUInput{sku("black", "m", 1299), sku("white", "l", 2599)}
		}
		product, err := service.HGCreateDraft(ctx, seller, keys[i], commerce.HGDraftInput{
			CategoryID: category, ProductType: commerce.HGPhysical, TemplateVersion: template.Version, Title: title, ImageURLs: []string{images[i]},
			Attributes: []commerce.HGAttributeValue{{AttributeID: "brand", Values: []string{"已审商品品牌"}}}, SKUs: skus,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			expectedSKU = product.SKUs[0].SKUID
		}
		if err = service.HGSubmit(ctx, seller, product.ProductID, product.Version); err != nil {
			t.Fatal(err)
		}
		if err = service.HGReview(ctx, admin, product.ProductID, true, "", product.Version+1); err != nil {
			t.Fatal(err)
		}
		if err = service.HGSetSale(ctx, seller, product.ProductID, product.Version+2, true); err != nil {
			t.Fatal(err)
		}
	}
	success = true
	return hgCommerceWebFixture{
		config: map[string]string{"categoryId": category, "categoryName": categoryName, "merchantId": shop,
			"expectedSkuId": expectedSKU, "matchedTitle": matchedTitle, "splitTitle": splitTitle},
		cleanup: cleanup,
	}
}
