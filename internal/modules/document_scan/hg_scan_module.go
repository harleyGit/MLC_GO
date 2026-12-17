package documentscan

import (
	UserJWT "MLC_GO/internal/modules/user/middleware"
	HGRouter "MLC_GO/internal/pkg/hg_router"
	HGMiddleware "MLC_GO/internal/pkg/middleware"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"net/http"
	"strings"
)

const hgScanModuleName = "scan"
const hgScanBasePath = "/api/v1/scan"

// HGScanModule 适配用户私有扫描 API。主服务启用前须配置能力就绪检查和私有存储，不从环境自动开放。
type HGScanModule struct {
	hgHandler *hgScanHandler // 通过依赖注入连接经过验收的存储、数据库与 Worker。
}

// HGNewScanModule 构造扫描 API 模块。不自行注册路由、不启动 Worker；依赖未注入时不返回可挂载模块。
func HGNewScanModule(backend HGScanBackend) *HGScanModule {
	if backend == nil {
		return nil
	}
	return &HGScanModule{hgHandler: &hgScanHandler{backend: backend, uploads: make(chan struct{}, 2), downloads: make(chan struct{}, 4)}}
}

func (m *HGScanModule) Name() string     { return hgScanModuleName }
func (m *HGScanModule) BasePath() string { return hgScanBasePath }

// HGScanRouteCatalog 用同一份声明生成目录；未安装的模块不应加入主应用路由目录。
func HGScanRouteCatalog() []HGRouter.RouteCatalogItem {
	return HGRouter.BuildRouteCatalogItems(hgScanRoutes(nil))
}

func hgScanRoutes(h *hgScanHandler) []HGRouter.RouteSpec {
	var put, removeInput, submit, view, result, removeJob http.HandlerFunc
	if h != nil {
		put, removeInput, submit, view, result, removeJob = h.hgPut, h.hgDeleteInput, h.hgSubmit, h.hgGet, h.hgDownload, h.hgDeleteJob
	}
	return []HGRouter.RouteSpec{
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodPut, hgScanBasePath, "/inputs/{inputId}", true, "上传本人私有扫描原件", put),
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodDelete, hgScanBasePath, "/inputs/{inputId}", true, "撤销本人原件和关联作业", removeInput),
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodPost, hgScanBasePath, "/jobs", true, "提交扫描作业快照", submit),
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodGet, hgScanBasePath, "/jobs/{jobId}", true, "查询本人作业", view),
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodGet, hgScanBasePath, "/jobs/{jobId}/result", true, "下载本人扫描结果字节", result),
		HGRouter.NewRouteSpec(hgScanModuleName, http.MethodDelete, hgScanBasePath, "/jobs/{jobId}", true, "撤销本人作业并清理结果", removeJob),
	}
}

// Handler 在模块内按声明匹配路径参数。公共 Guard 当前只查固定字符串；
// 扫描专用适配器只为匹配到声明的具体路径应用同一个 Guard，签名继续使用真实的 StripPrefix 后路径。
func (m *HGScanModule) Handler() http.Handler {
	specs := hgScanRoutes(m.hgHandler)
	mux := http.NewServeMux()
	HGRouter.BindRouteSpecs(mux, specs)
	authenticated := UserJWT.AuthMiddleware(mux)
	rules := make(map[string]HGMiddleware.APIRule, len(specs))
	for _, spec := range specs {
		rules[spec.Method+" "+spec.SubPath] = HGMiddleware.APIRule{
			Methods: map[string]bool{spec.Method: true}, NeedAuth: spec.NeedAuth, Version: spec.Version,
		}
	}
	return HGMiddleware.JSONHeaderMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		_, pattern := mux.Handler(r)
		rule, found := rules[pattern]
		// 所有扫描路径由固定 ASCII 片段和 UUID 构成，不允许百分号编码的歧义路径。
		if !found || r.URL.RawPath != "" || strings.Contains(r.URL.Path, "%") {
			HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.RequestURI)
			return
		}
		if !rule.Methods[r.Method] {
			HGResponse.HGFailError(w, r, http.StatusMethodNotAllowed, HGResponse.RequestMethod, hgerrors.HGCommonMethodNotAllowed)
			return
		}
		if strings.Contains(pattern, "{") {
			pieces := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
			if len(pieces) < 2 {
				HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.RequestURI)
				return
			}
			if _, ok := hgScanUUID(pieces[1]); !ok {
				HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.RequestURI)
				return
			}
		}
		rule.Path = r.URL.Path
		HGMiddleware.APIGuardMiddleware([]HGMiddleware.APIRule{rule})(authenticated).ServeHTTP(w, r)
	}))
}
