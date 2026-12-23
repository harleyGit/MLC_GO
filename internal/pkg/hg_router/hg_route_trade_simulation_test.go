package HGRouterPackage

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	"MLC_GO/internal/modules/commerce"

	"github.com/go-openapi/spec"
	"github.com/go-openapi/swag"
)

// TestHGSimSwaggerRoutes 防止独立模拟部署的机器可读契约遗漏或多声明接口。
func TestHGSimSwaggerRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/trade/swagger.yaml")
	if err != nil {
		t.Fatal(err)
	}
	yamlDoc, err := swag.BytesToYAMLDoc(raw)
	if err != nil {
		t.Fatal(err)
	}
	jsonDoc, err := swag.YAMLToJSON(yamlDoc)
	if err != nil {
		t.Fatal(err)
	}
	var api spec.Swagger
	if err := json.Unmarshal(jsonDoc, &api); err != nil {
		t.Fatal(err)
	}
	if api.Swagger != "2.0" || api.BasePath != HGCommerceBasePath+"/simulation" || api.Paths == nil {
		t.Fatal("模拟交易 Swagger 版本或路由前缀不符")
	}
	if err := spec.ExpandSpec(&api, &spec.ExpandOptions{PathLoader: func(string) (json.RawMessage, error) {
		return nil, errors.New("模拟交易契约须独立解析，不加载外部引用")
	}}); err != nil {
		t.Fatal(err)
	}
	type hgOperation struct {
		method string // 标准 HTTP 方法。
		path   string // 包含 Commerce 和 simulation 前缀的实际路径。
	}
	documented := make(map[hgOperation]bool)
	for path, item := range api.Paths.Paths {
		operations := map[string]*spec.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put, http.MethodPatch: item.Patch,
			http.MethodDelete: item.Delete, http.MethodHead: item.Head, http.MethodOptions: item.Options,
		}
		for method, operation := range operations {
			if operation == nil {
				continue
			}
			if operation.Responses == nil || operation.Responses.StatusCodeResponses[http.StatusOK].Schema == nil ||
				operation.Responses.Default == nil || operation.Responses.Default.Schema == nil {
				t.Errorf("%s %s 缺少成功或错误响应契约", method, path)
			}
			documented[hgOperation{method, api.BasePath + path}] = true
		}
	}
	handler := (&commerce.HGHandler{}).HGWithSimTrade(&commerce.HGSimTradeStore{})
	for _, route := range hgCommerceSimulationRoutes(handler) {
		key := hgOperation{route.Method, route.FullPath}
		if !documented[key] {
			t.Errorf("漏记模拟交易路由：%s %s", key.method, key.path)
		}
		delete(documented, key)
	}
	if len(documented) != 0 {
		t.Errorf("Swagger 有未注册的模拟交易路由：%v", documented)
	}
}
