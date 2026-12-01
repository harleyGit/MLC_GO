package media

import (
	HGRouter "MLC_GO/internal/pkg/hg_router"
	Permission "MLC_GO/internal/pkg/permission"
	Response "MLC_GO/internal/response"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

func hgSceneRoutes(h *HGHandler) []HGRouter.RouteSpec {
	var options, list, detail, rules, create, update, remove http.HandlerFunc
	if h != nil {
		options, list, detail, rules = h.hgSceneOptions, h.hgSceneList, h.hgSceneDetail, h.hgSceneRules
		create, update, remove = h.hgSceneCreate, h.hgSceneUpdate, h.hgSceneDelete
	}
	return []HGRouter.RouteSpec{
		HGRouter.NewRouteSpec("media", http.MethodGet, hgBasePath, "/scenes", true, "分页查询已启用的上传场景", options),
		HGRouter.NewRouteSpec("media", http.MethodGet, hgBasePath, "/admin/scenes/list", true, "分页盘点文件场景", list, Permission.HGMediaSceneRead),
		HGRouter.NewRouteSpec("media", http.MethodGet, hgBasePath, "/admin/scenes/detail", true, "查询单个文件场景", detail, Permission.HGMediaSceneRead),
		HGRouter.NewRouteSpec("media", http.MethodGet, hgBasePath, "/admin/scenes/rules", true, "查询场景表单可选的 MIME 类型和大小上限", rules, Permission.HGMediaSceneRead, Permission.HGMediaSceneWrite),
		HGRouter.NewRouteSpec("media", http.MethodPost, hgBasePath, "/admin/scenes/create", true, "创建自定义文件场景", create, Permission.HGMediaSceneRead, Permission.HGMediaSceneWrite),
		HGRouter.NewRouteSpec("media", http.MethodPost, hgBasePath, "/admin/scenes/update", true, "修改文件场景的名称和上传限制", update, Permission.HGMediaSceneRead, Permission.HGMediaSceneWrite),
		HGRouter.NewRouteSpec("media", http.MethodPost, hgBasePath, "/admin/scenes/delete", true, "逻辑删除文件场景，不删除文件", remove, Permission.HGMediaSceneRead, Permission.HGMediaSceneWrite),
	}
}

func hgSceneQuery(r *http.Request, allowed ...string) (url.Values, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, HGErrInvalid
	}
	for key, items := range values {
		if len(items) != 1 || !slices.Contains(allowed, key) {
			return nil, HGErrInvalid
		}
	}
	return values, nil
}

func hgScenePageQuery(r *http.Request, admin bool) (module, cursor, prefix string, limit int, err error) {
	allowed := []string{"module", "cursor", "limit"}
	if admin {
		allowed = append(allowed, "prefix")
	}
	values, err := hgSceneQuery(r, allowed...)
	if err != nil {
		return "", "", "", 0, err
	}
	module, cursor, prefix = values.Get("module"), values.Get("cursor"), values.Get("prefix")
	limit = 20
	if raw := values.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
	}
	if err != nil || limit < 1 || limit > 50 || module != "" && !slices.Contains(hgSceneModules, module) ||
		cursor != "" && !hgSceneCode.MatchString(cursor) || prefix != "" && !hgSceneCode.MatchString(prefix) {
		return "", "", "", 0, HGErrInvalid
	}
	return module, cursor, prefix, limit, nil
}

func (h *HGHandler) hgSceneOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgUser(w, r); !ok {
		return
	}
	module, cursor, _, limit, err := hgScenePageQuery(r, false)
	if err != nil {
		hgFailScene(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	items, err := h.service.hgSceneOptions(ctx, module, cursor, limit)
	hgSceneResult(w, r, items, err)
}

func (h *HGHandler) hgSceneList(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgUser(w, r); !ok {
		return
	}
	module, cursor, prefix, limit, err := hgScenePageQuery(r, true)
	if err != nil {
		hgFailScene(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	items, err := h.service.hgSceneList(ctx, module, cursor, prefix, limit)
	hgSceneResult(w, r, items, err)
}

func (h *HGHandler) hgSceneDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgUser(w, r); !ok {
		return
	}
	query, err := hgSceneQuery(r, "purpose")
	if err != nil || !hgSceneCode.MatchString(query.Get("purpose")) {
		hgFailScene(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	item, err := h.service.hgSceneDetail(ctx, query.Get("purpose"))
	hgSceneResult(w, r, item, err)
}

func (h *HGHandler) hgSceneCreate(w http.ResponseWriter, r *http.Request) {
	hgSceneMutation(h, w, r, h.service.hgSceneCreate)
}

func (h *HGHandler) hgSceneRules(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgUser(w, r); !ok {
		return
	}
	query, err := hgSceneQuery(r, "purpose")
	if err != nil {
		hgFailScene(w, r, err)
		return
	}
	items, err := hgSceneMIMERules(query.Get("purpose"))
	hgSceneResult(w, r, items, err)
}

func (h *HGHandler) hgSceneUpdate(w http.ResponseWriter, r *http.Request) {
	hgSceneMutation(h, w, r, h.service.hgSceneUpdate)
}

func (h *HGHandler) hgSceneDelete(w http.ResponseWriter, r *http.Request) {
	hgSceneMutation(h, w, r, h.service.hgSceneDelete)
}

func hgSceneMutation[T any](h *HGHandler, w http.ResponseWriter, r *http.Request, write func(context.Context, string, T) error) {
	actor, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	var req T
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		hgFailScene(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	err := write(ctx, actor, req)
	hgSceneResult(w, r, true, err)
}

func hgSceneResult[T any](w http.ResponseWriter, r *http.Request, data T, err error) {
	if err != nil {
		hgFailScene(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	Response.SuccessResult(w, r, data)
}

func hgFailScene(w http.ResponseWriter, r *http.Request, err error) {
	status, result := http.StatusServiceUnavailable, Response.DatabaseError
	var inputErr *hgSceneInputError
	switch {
	case errors.As(err, &inputErr):
		status, result = http.StatusBadRequest, Response.InvalidParam
		result.Message = inputErr.message
	case errors.Is(err, HGErrInvalid):
		status, result = http.StatusBadRequest, Response.InvalidParam
		result.Message = "场景编码、名称、文件类型或大小不符合规则"
	case errors.Is(err, HGErrConflict):
		status, result = http.StatusConflict, Response.InvalidParam
		result.Message = "场景编码已使用或配置已更新，请重新查询"
	case errors.Is(err, HGErrNotFound):
		status, result = http.StatusNotFound, Response.InvalidParam
		result.Message = "文件场景不存在"
	}
	Response.HGFailStatus(w, r, status, result)
}
