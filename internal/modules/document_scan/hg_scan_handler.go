package documentscan

import (
	HGContext "MLC_GO/internal/pkg/hg_context"
	"MLC_GO/internal/pkg/logHG"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HGScanUpload 是已验证的请求快照；临时文件只在接收请求生命周期内可读。
type HGScanUpload struct {
	SHA256 [32]byte      // 由后端从实际字节计算的 SHA-256。
	Bytes  int64         // 实际字节数，已限制在 40 MiB。
	MIME   string        // 只用于分发给隔离的解码器，不证明容器可解码。
	Reader io.ReadSeeker // 重置到偏移 0 的短期只读来源，不得在调用返回后持有。
}

// HGScanDownload 是已验证归属、可见性及过期时间的流式结果。
type HGScanDownload struct {
	MIME   string        // 由引擎产物元数据确定，不接受请求提供的 MIME。
	Bytes  int64         // 原始 HTTP 实体的长度。
	SHA256 [32]byte      // 未压缩 HTTP 实体的摘要。
	Body   io.ReadCloser // 非空的已打开私有读取流，handler 负责关闭。
}

// HGScanBackend 为 HTTP 适配层所需的扫描能力。所有方法必须使用 owner 进行数据隔离；
// owner 只来自已验证 JWT。返回值 bool 表示新建成功，false 表示幂等重放。
type HGScanBackend interface {
	HGPutScanInput(ctx context.Context, owner, inputID string, input HGScanUpload) (HGScanInput, bool, error)
	HGDeleteScanInput(ctx context.Context, owner, inputID string) (HGScanDeleteReceipt, error)
	HGCreateScanJob(ctx context.Context, owner, key string, spec HGScanJobSpec) (HGScanJob, bool, error)
	HGGetScanJob(ctx context.Context, owner, jobID string) (HGScanJob, error)
	HGOpenScanResult(ctx context.Context, owner, jobID string) (HGScanDownload, error)
	HGDeleteScanJob(ctx context.Context, owner, jobID string) (HGScanDeleteReceipt, error)
}

type hgScanHandler struct {
	backend   HGScanBackend // 处理归属、幂等、持久化和清理。
	uploads   chan struct{} // 每实例最多两条同时上传的流。
	downloads chan struct{} // 每实例最多四条同时下载的流。
}

var hgScanIdempotencyKey = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)
var hgScanDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// hgScanFailure 映射项目既有状态和业务字典，不回显文件名、摘要、坐标或底层存储错误。
func hgScanFailure(w http.ResponseWriter, r *http.Request, err error) {
	definition := hgerrors.Resolve(err)
	legacy := HGResponse.InternalError
	switch definition.HTTPStatus {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		legacy = HGResponse.InvalidParam
	case http.StatusNotFound:
		legacy = HGResponse.FileNotFound
	case http.StatusConflict:
		legacy = HGResponse.Conflict
	case http.StatusGone:
		legacy = HGResponse.Gone
	case http.StatusRequestEntityTooLarge:
		legacy = HGResponse.RequestTooLarge
	case http.StatusUnsupportedMediaType:
		legacy = HGResponse.FileTypeNotAllowed
	case http.StatusRequestTimeout:
		legacy = HGResponse.RequestTimeout
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "2")
		legacy = HGResponse.RateLimit
	case http.StatusServiceUnavailable:
		w.Header().Set("Retry-After", "2")
		legacy = HGResponse.ServiceUnavailable
	}
	HGResponse.HGFailError(w, r, definition.HTTPStatus, legacy, err)
}

func hgScanIdentity(w http.ResponseWriter, r *http.Request, param string) (string, string, bool) {
	owner, ok := HGContext.CurrentUserID(r)
	if !ok {
		HGResponse.FailTokenInvalid(w, r, HGResponse.TokenInvalidFailDesc)
		return "", "", false
	}
	if param == "" {
		return owner, "", true
	}
	id, valid := hgScanUUID(r.PathValue(param))
	if !valid {
		hgScanFailure(w, r, hgerrors.HGCommonNotFound)
		return "", "", false
	}
	return owner, id, true
}

func (h *hgScanHandler) hgPut(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := hgScanIdentity(w, r, "inputId")
	if !ok {
		return
	}
	if !hgScanRequestMIME(r, "application/octet-stream") {
		hgScanFailure(w, r, hgerrors.HGMediaTypeUnsupported)
		return
	}
	digest := r.Header.Get("X-Content-SHA256")
	if !hgScanDigest.MatchString(digest) {
		hgScanFailure(w, r, hgerrors.HGCommonInvalidParam)
		return
	}
	if r.ContentLength > hgMaxScanInput {
		hgScanFailure(w, r, hgerrors.HGCommonBodyTooLarge)
		return
	}
	select {
	case h.uploads <- struct{}{}:
		defer func() { <-h.uploads }()
	default:
		hgScanFailure(w, r, hgerrors.HGCommonRateLimited)
		return
	}
	deadline := time.Now().Add(60 * time.Second)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(deadline) == nil {
		defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
	}
	file, input, err := hgSpoolScanInput(http.MaxBytesReader(w, r.Body, hgMaxScanInput), digest)
	if err != nil {
		hgScanFailure(w, r, err)
		return
	}
	defer hgCloseScanTemp(file)
	result, created, err := h.backend.HGPutScanInput(ctx, owner, id, input)
	hgWriteScanValue(w, r, result, err, created, http.StatusCreated)
}

// hgSpoolScanInput 在隔离的临时文件中边写边算摘要，探测头部后回到文件起点；不在业务 HTTP 进程解码。
func hgSpoolScanInput(body io.Reader, wanted string) (*os.File, HGScanUpload, error) {
	file, err := os.CreateTemp("", "mlc-scan-input-*")
	if err != nil {
		return nil, HGScanUpload{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	// POSIX 上立即解除目录链接：即使进程退出也不会留下临时文档，现有文件描述符仍可读取。
	_ = os.Remove(file.Name())
	ready := false
	defer func() {
		if !ready {
			hgCloseScanTemp(file)
		}
	}()
	hash := sha256.New()
	bytes, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, hgMaxScanInput+1))
	switch {
	case bytes > hgMaxScanInput:
		return nil, HGScanUpload{}, hgerrors.HGCommonBodyTooLarge
	case err != nil:
		var maxBytes *http.MaxBytesError
		var path *os.PathError
		switch {
		case errors.As(err, &maxBytes):
			return nil, HGScanUpload{}, hgerrors.HGCommonBodyTooLarge
		case errors.Is(err, os.ErrDeadlineExceeded):
			return nil, HGScanUpload{}, hgerrors.HGCommonTimeout
		case errors.As(err, &path):
			return nil, HGScanUpload{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
		default:
			return nil, HGScanUpload{}, hgerrors.Wrap(hgerrors.HGCommonInvalidParam, err)
		}
	case bytes == 0:
		return nil, HGScanUpload{}, hgerrors.HGCommonInvalidParam
	}
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	if hex.EncodeToString(digest[:]) != wanted {
		return nil, HGScanUpload{}, hgerrors.HGCommonUnprocessable
	}
	var head [512]byte
	n, err := file.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return nil, HGScanUpload{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	contentType := hgScanContentType(head[:n])
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "application/pdf", "image/tiff", "image/heic", "image/avif":
	default:
		return nil, HGScanUpload{}, hgerrors.HGMediaTypeUnsupported
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, HGScanUpload{}, hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	}
	ready = true
	return file, HGScanUpload{SHA256: digest, Bytes: bytes, MIME: contentType, Reader: file}, nil
}

// hgScanContentType 对 net/http 未登记的 HEIF、AVIF、TIFF 只做有限字节分流；
// 页数、方向、像素和帧的判断在无网络扫描沙箱中再次完成。
func hgScanContentType(head []byte) string {
	if len(head) >= 4 && (string(head[:4]) == "II*\x00" || string(head[:4]) == "MM\x00*") {
		return "image/tiff"
	}
	if len(head) >= 16 && string(head[4:8]) == "ftyp" {
		boxEnd := int(binary.BigEndian.Uint32(head[:4]))
		if boxEnd >= 16 && boxEnd <= len(head) && boxEnd%4 == 0 {
			mime := ""
			for pos := 8; pos < boxEnd; pos += 4 {
				if pos == 12 {
					continue // 跳过容器次版本号。
				}
				switch string(head[pos : pos+4]) {
				case "avif":
					return "image/avif"
				case "heic", "heix", "mif1":
					mime = "image/heic"
				}
			}
			if mime != "" {
				return mime
			}
		}
	}
	return http.DetectContentType(head)
}

func hgCloseScanTemp(file *os.File) {
	_ = file.Close()
	if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
		logHG.ErrFInfo("扫描请求临时文件未能回收：error_type=%T", err)
	}
}

func hgScanRequestMIME(r *http.Request, expected string) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && contentType == expected && strings.TrimSpace(r.Header.Get("Content-Encoding")) == ""
}

func (h *hgScanHandler) hgSubmit(w http.ResponseWriter, r *http.Request) {
	owner, _, ok := hgScanIdentity(w, r, "")
	if !ok {
		return
	}
	if !hgScanRequestMIME(r, "application/json") {
		hgScanFailure(w, r, hgerrors.HGMediaTypeUnsupported)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !hgScanIdempotencyKey.MatchString(key) {
		hgScanFailure(w, r, hgerrors.HGCommonInvalidParam)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hgMaxScanJobBody))
	if err != nil {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			hgScanFailure(w, r, hgerrors.HGCommonBodyTooLarge)
		} else {
			hgScanFailure(w, r, hgerrors.HGCommonInvalidParam)
		}
		return
	}
	spec, err := hgDecodeScanJob(body)
	if err != nil {
		hgScanFailure(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	result, created, err := h.backend.HGCreateScanJob(ctx, owner, key, spec)
	hgWriteScanValue(w, r, result, err, created, http.StatusAccepted)
}

func (h *hgScanHandler) hgGet(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := hgScanIdentity(w, r, "jobId")
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	result, err := h.backend.HGGetScanJob(ctx, owner, id)
	hgWriteScanValue(w, r, result, err, false, 0)
}

func (h *hgScanHandler) hgDeleteInput(w http.ResponseWriter, r *http.Request) {
	h.hgDelete(w, r, "inputId", h.backend.HGDeleteScanInput)
}

func (h *hgScanHandler) hgDeleteJob(w http.ResponseWriter, r *http.Request) {
	h.hgDelete(w, r, "jobId", h.backend.HGDeleteScanJob)
}

func (h *hgScanHandler) hgDelete(w http.ResponseWriter, r *http.Request, param string,
	remove func(context.Context, string, string) (HGScanDeleteReceipt, error)) {
	owner, id, ok := hgScanIdentity(w, r, param)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	receipt, err := remove(ctx, owner, id)
	hgWriteScanValue(w, r, receipt, err, true, http.StatusAccepted)
}

var hgScanResultExtensions = map[string]string{"application/json": ".json", "application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png"}

func (h *hgScanHandler) hgDownload(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := hgScanIdentity(w, r, "jobId")
	if !ok {
		return
	}
	select {
	case h.downloads <- struct{}{}:
		defer func() { <-h.downloads }()
	default:
		hgScanFailure(w, r, hgerrors.HGCommonRateLimited)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	controller := http.NewResponseController(w)
	if deadline, ok := ctx.Deadline(); ok && controller.SetWriteDeadline(deadline) == nil {
		defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	}
	result, err := h.backend.HGOpenScanResult(ctx, owner, id)
	if err != nil {
		hgScanFailure(w, r, err)
		return
	}
	if result.Body != nil {
		defer result.Body.Close()
	}
	extension := hgScanResultExtensions[result.MIME]
	if result.Body == nil || extension == "" || result.Bytes <= 0 {
		hgScanFailure(w, r, hgerrors.HGCommonUnavailable)
		return
	}
	w.Header().Set("Content-Type", result.MIME)
	w.Header().Set("Content-Length", strconv.FormatInt(result.Bytes, 10))
	w.Header().Set("Content-Disposition", `attachment; filename="scan`+extension+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Content-SHA256", hex.EncodeToString(result.SHA256[:]))
	w.WriteHeader(http.StatusOK)
	if _, err := io.CopyN(w, result.Body, result.Bytes); err != nil {
		logHG.ErrFInfo("扫描结果流提前结束：error_type=%T", err)
	}
}

func hgWriteScanValue[T any](w http.ResponseWriter, r *http.Request, result T, err error, created bool, status int) {
	if err != nil {
		hgScanFailure(w, r, err)
		return
	}
	if !created {
		status = http.StatusOK
	}
	HGResponse.HGSuccessStatus(w, r, status, result)
}
