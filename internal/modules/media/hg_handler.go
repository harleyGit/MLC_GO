package media

import (
	HGContext "MLC_GO/internal/pkg/hg_context"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// HGHandler 提供本人隔离上传和受 IAM 限制的管理操作；不会通过列表返回对象读取地址。
type HGHandler struct {
	service *HGService // 媒体元数据服务；依赖受信用户上下文。
}

// HGNewHandler 构造媒体 HTTP 入口，不从请求接受 owner、bucket 或 object key。
func HGNewHandler(service *HGService) *HGHandler { return &HGHandler{service: service} }

func (h *HGHandler) hgUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, ok := HGContext.CurrentUserID(r)
	if !ok {
		HGResponse.FailTokenInvalid(w, r, "请先登录")
	}
	return owner, ok
}

func hgFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, HGErrInvalid):
		HGResponse.HGFailStatus(w, r, http.StatusBadRequest, HGResponse.InvalidParam)
	case errors.Is(err, HGErrConflict):
		HGResponse.HGFailStatus(w, r, http.StatusConflict, HGResponse.InvalidParam)
	case errors.Is(err, HGErrNotFound):
		HGResponse.HGFailError(w, r, http.StatusNotFound, HGResponse.InvalidParam, hgerrors.Wrap(hgerrors.HGMediaFileNotFound, err))
	default:
		HGResponse.HGFailError(w, r, http.StatusServiceUnavailable, HGResponse.DatabaseError, err)
	}
}

// hgUploadUnavailable 在未装配隔离存储时报告停用；请求签名和 JWT 由路由组校验。
func hgUploadUnavailable(w http.ResponseWriter, r *http.Request) {
	HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.HGErrorResult{
		Code:    HGResponse.ServiceUnavailableCode,
		Message: "当前环境未启用媒体隔离上传",
	})
}

// HGInitUpload 要求显式上传业务类型；JSON 限制为 4 KiB，不接收任意额外字段。
func (h *HGHandler) HGInitUpload(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	var req HGUploadRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	result, err := h.service.HGInit(r.Context(), owner, req)
	if err != nil {
		hgFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, result)
}

// HGCompleteUpload 仅在本人会话真实对象长度匹配后转为 processing，不等于审核通过。
func (h *HGHandler) HGCompleteUpload(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	var req struct {
		UploadID string `json:"upload_id"` // 本人上传会话 UUID，必须与数据库会话归属一致。
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	result, err := h.service.HGComplete(r.Context(), owner, req.UploadID)
	if err != nil {
		hgFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, result)
}

// HGAssetStatus 返回本人对象元数据；未经独立审核时没有公开下载能力。
func (h *HGHandler) HGAssetStatus(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	result, err := h.service.HGAssetStatus(r.Context(), owner, r.URL.Query().Get("asset_id"))
	if err != nil {
		hgFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, result)
}

// HGOwnerDownload 只向经 JWT 验证的原上传者签发短时私有链接；不承担 IM 接收方或商家全员权限。
func (h *HGHandler) HGOwnerDownload(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	link, err := h.service.HGOwnerDownload(r.Context(), owner, r.URL.Query().Get("asset_id"))
	if err != nil {
		hgFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, map[string]any{"download_url": link, "expires_in": 30})
}

// HGInventoryList 全平台新旧媒体只读盘点；RouteSpec 先验证活动管理员和 media:inventory:read。
// kind 和 purpose 均可省略或组合；limit 默认 20、最大 50，游标绑定整组筛选。
func (h *HGHandler) HGInventoryList(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		hgFail(w, r, HGErrInvalid)
		return
	}
	for key, values := range query {
		if len(values) != 1 || (key != "kind" && key != "purpose" && key != "cursor" && key != "limit") {
			hgFail(w, r, HGErrInvalid)
			return
		}
	}
	limit := 20
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 50 {
			hgFail(w, r, HGErrInvalid)
			return
		}
		limit = parsed
	}
	filter := hgInventoryFilter{kind: query.Get("kind"), purpose: query.Get("purpose"), sceneAware: query.Has("purpose")}
	cursor := query.Get("cursor")
	if !filter.valid() || len(cursor) > 90 {
		hgFail(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	page, err := h.service.hgInventoryForActor(ctx, actor, filter, cursor, limit)
	if err != nil {
		hgFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	HGResponse.SuccessResult(w, r, page)
}
