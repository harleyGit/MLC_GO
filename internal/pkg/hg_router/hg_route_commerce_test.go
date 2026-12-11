package HGRouterPackage

import (
	commerce "MLC_GO/internal/modules/commerce"
	permission "MLC_GO/internal/pkg/permission"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestHGCommerceCatalogGuardAndRootPrefix(t *testing.T) {
	t.Setenv("SERVER_ENV", "debug")
	items := HGCommerceRouteCatalog()
	rules := hgRouteGuardRules(hgCommerceRoutes(nil))
	// 同一路径的读写共用一条 Guard 方法规则，模板读写同样进入目录。
	if len(items) != 70 || len(rules) != 59 {
		t.Fatalf("生产商品路由或 Guard 数量不一致：%d %d", len(items), len(rules))
	}
	for _, item := range items {
		found := false
		for _, rule := range rules {
			if item.Path == HGCommerceBasePath+rule.Path && rule.Methods[item.Method] && item.NeedAuth && rule.NeedAuth {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("接口缺少 JWT/API Guard：%s %s", item.Method, item.Path)
		}
		// 交易写路由虽可发现，环境与渠道均必须在处理器内 fail-closed。
	}
	group := HGNewCommerceRouteGroup(nil, nil)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/products"}, {http.MethodGet, "/categories"}, {http.MethodGet, "/categories/template"},
		{http.MethodGet, "/admin/categories"}, {http.MethodPost, "/admin/categories/edit"}, {http.MethodPost, "/admin/categories/delete"},
		{http.MethodGet, "/admin/categories/template"}, {http.MethodPost, "/admin/categories/template"}, {http.MethodPost, "/admin/categories/template/publish"},
		{http.MethodPost, "/admin/categories/images"}, {http.MethodGet, "/admin/categories/images/unused"}, {http.MethodPost, "/admin/categories/images/delete"},
		{http.MethodGet, "/admin/products/detail"}, {http.MethodGet, "/merchant/products/compose"}, {http.MethodPut, "/merchant/products/compose"},
		{http.MethodGet, "/merchant/products/workspace"}, {http.MethodPut, "/merchant/products/workspace"},
		{http.MethodPost, "/merchant/products/compose/validate"}, {http.MethodPost, "/merchant/products/workspace/validate"},
		{http.MethodPost, "/merchant/products/submit"}, {http.MethodPost, "/merchant/images/delete"},
		{http.MethodPost, "/orders/payment"}, {http.MethodPost, "/admin/simulated-payment/settle"},
	} {
		request := httptest.NewRequest(route.method, HGCommerceBasePath+route.path, nil)
		request.URL.Path = strings.TrimPrefix(request.URL.Path, HGCommerceBasePath)
		writer := httptest.NewRecorder()
		group.ServeHTTP(writer, request)
		if writer.Code == http.StatusNotFound || writer.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("根入口 StripPrefix 后路由不可达：%s %s %d", route.method, route.path, writer.Code)
		}
	}
}

func TestHGCommerceFormalCheckoutOnlyInMatchedPreOrProd(t *testing.T) {
	mock := hgConfigureDeleteFenceTest(t)
	before := viper.GetString("runtime.loaded_env")
	t.Cleanup(func() { viper.Set("runtime.loaded_env", before) })
	for _, tc := range []struct {
		process string
		loaded  string
		want    int
	}{
		{"debug", "debug", http.StatusNotFound},
		{"pre", "debug", http.StatusNotFound},
		{"pre", "pre", http.StatusServiceUnavailable},
		{"prod", "prod", http.StatusServiceUnavailable},
	} {
		t.Run(tc.process+"/"+tc.loaded, func(t *testing.T) {
			t.Setenv("SERVER_ENV", tc.process)
			viper.Set("runtime.loaded_env", tc.loaded)
			path := "/checkout/preview"
			root := http.NewServeMux()
			root.Handle(HGCommerceBasePath+"/", http.StripPrefix(HGCommerceBasePath, HGNewCommerceRouteGroup(commerce.HGNewHandler(nil, nil), nil)))
			request := hgSignedPermissionRequest(t, http.MethodPost, path, "valid")
			request.URL.Path = HGCommerceBasePath + path
			if tc.want == http.StatusServiceUnavailable {
				hgExpectActivePermissionSession(mock)
			}
			writer := httptest.NewRecorder()
			root.ServeHTTP(writer, request)
			if writer.Code != tc.want {
				t.Fatalf("正式结算环境边界状态=%d，期望=%d", writer.Code, tc.want)
			}
		})
	}
}

func TestHGCommercePaymentCallbackJWTGuardAndIAM(t *testing.T) {
	mock := hgConfigureDeleteFenceTest(t)
	for _, path := range []string{"/admin/simulated-payment/callback", "/admin/simulated-payment/settle"} {
		for _, tc := range []struct {
			name, token  string
			allowed      bool
			badSignature bool
			want         int
		}{
			{"无登录", "", false, false, http.StatusUnauthorized},
			{"伪造令牌", "invalid", false, false, http.StatusUnauthorized},
			{"无管理员权限", "valid", false, false, http.StatusForbidden},
			{"错误 API 签名", "valid", true, true, http.StatusUnauthorized},
			{"管理员通过守卫后仍受环境开关限制", "valid", true, false, http.StatusServiceUnavailable},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				t.Setenv("SERVER_ENV", "prod")
				t.Setenv("MLC_COMMERCE_DEBUG_TRADING", "true")
				stub := &hgRouteAuthorizerStub{hgAllowed: map[string]bool{string(permission.HGMallMerchantReview): tc.allowed}}
				root := http.NewServeMux()
				root.Handle(HGCommerceBasePath+"/", http.StripPrefix(HGCommerceBasePath, HGNewCommerceRouteGroup(commerce.HGNewHandler(nil, nil), stub)))
				request := hgSignedPermissionRequest(t, http.MethodPost, path, tc.token)
				request.URL.Path = HGCommerceBasePath + path
				if tc.badSignature {
					request.Header.Set("X-Signature", "bad")
				}
				if tc.token == "valid" && !tc.badSignature {
					hgExpectActivePermissionSession(mock)
				}
				writer := httptest.NewRecorder()
				root.ServeHTTP(writer, request)
				if writer.Code != tc.want {
					t.Fatalf("JWT/API Guard/IAM 状态=%d，期望=%d", writer.Code, tc.want)
				}
			})
		}
	}
}
