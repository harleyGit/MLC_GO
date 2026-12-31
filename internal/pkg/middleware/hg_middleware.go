package HGMiddlewarePackage

import (
	"MLC_GO/internal/pkg/logHG"
	UtilsPackage "MLC_GO/internal/pkg/utils"
	HGResponsePakcage "MLC_GO/internal/response"
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Middleware 表示一个可组合的 HTTP 中间件。
type Middleware func(http.Handler) http.Handler

// Chain 在启动阶段把中间件链装配为最终 handler，避免请求期重复构建。
// 执行顺序：从右到左（最后一个中间件最先执行）。
func Chain(base http.Handler, middlewares ...Middleware) http.Handler {
	if base == nil {
		return nil
	}

	wrapped := base
	for i := len(middlewares) - 1; i >= 0; i-- {
		if middlewares[i] == nil {
			continue
		}
		wrapped = middlewares[i](wrapped)
	}

	return wrapped
}

// ChainInterceptors 兼容旧方法名。
func ChainInterceptors(base http.Handler, middlewares ...Middleware) http.Handler {
	return Chain(base, middlewares...)
}

// region 基础中间件

// RecoverMiddleware 统一拦截 panic，防止请求链路异常中断。
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hgTracked, ok := w.(*hgAccessLogResponseWriter)
		if !ok {
			hgTracked = &hgAccessLogResponseWriter{ResponseWriter: w}
			w = hgTracked
		}
		defer func() {
			if err := recover(); err != nil {
				// 已发送的流或 JSON 不可再追加错误体，交给 net/http 中止连接。
				if hgTracked.status != 0 {
					panic(http.ErrAbortHandler)
				}
				HGResponsePakcage.HGFailStatus(w, r, http.StatusInternalServerError,
					HGResponsePakcage.HGErrorResult{Code: HGResponsePakcage.InternalErrorCode, Message: "服务器繁忙，请稍后重试"},
				)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// RecoverInterceptor 兼容旧方法名。
func RecoverInterceptor(next http.Handler) http.Handler {
	return RecoverMiddleware(next)
}

// CORSMiddleware 统一处理跨域请求与预检响应。
func CORSMiddleware(next http.Handler) http.Handler {
	allowedOrigins := loadCORSAllowedOrigins()
	allowMethods := "GET, POST, PUT, DELETE, PATCH, OPTIONS"
	allowHeaders := strings.Join(corsAllowedHeaders, ", ")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			w.Header().Add("Vary", "Origin")
		}
		_, originAllowed := allowedOrigins[origin]
		if originAllowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		if r.Method == http.MethodOptions && origin != "" {
			if !originAllowed || !corsPreflightAllowed(r) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Methods", allowMethods)
			w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func loadCORSAllowedOrigins() map[string]struct{} {
	raw := strings.TrimSpace(os.Getenv(corsAllowedOriginsEnv))
	origins := corsDefaultAllowedOrigins
	if raw != "" {
		origins = strings.Split(raw, ",")
	}
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			allowed[origin] = struct{}{}
		}
	}
	return allowed
}

func corsPreflightAllowed(r *http.Request) bool {
	method := strings.ToUpper(strings.TrimSpace(r.Header.Get("Access-Control-Request-Method")))
	if _, ok := corsAllowedMethods[method]; !ok {
		return false
	}
	for _, header := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
		header = strings.TrimSpace(header)
		if header != "" && !corsHeaderAllowed(header) {
			return false
		}
	}
	return true
}

func corsHeaderAllowed(header string) bool {
	for _, allowed := range corsAllowedHeaders {
		if strings.EqualFold(header, allowed) {
			return true
		}
	}
	return false
}

// CORSInterceptor 兼容旧方法名。
func CORSInterceptor(next http.Handler) http.Handler {
	return CORSMiddleware(next)
}

// JSONHeaderMiddleware 统一设置 JSON 响应头，保证客户端按 JSON 解析。
func JSONHeaderMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		next.ServeHTTP(w, r)
	})
}

// JSONHeaderInterceptor 兼容旧方法名。
func JSONHeaderInterceptor(next http.Handler) http.Handler {
	return JSONHeaderMiddleware(next)
}

// RequestIDMiddleware 注入请求链路追踪 ID，日志统一交给 AccessLogMiddleware 采样输出。
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tid := UtilsPackage.GenerateTID()
		w.Header().Set("X-Request-ID", tid)
		ctx := UtilsPackage.InjectTID(r.Context(), tid)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequestTIDInterceptor 兼容旧方法名。
func RequestTIDInterceptor(next http.Handler) http.Handler {
	return RequestIDMiddleware(next)
}

// TIDMiddleware 兼容旧方法名。
func TIDMiddleware(next http.Handler) http.Handler {
	return RequestIDMiddleware(next)
}

// endregion

// region 访问日志中间件（带采样）

const accessLogTag = "access_log"
const accessLogSampleRateEnv = "HG_ACCESS_LOG_SAMPLE_RATE"

const corsAllowedOriginsEnv = "HG_CORS_ALLOWED_ORIGINS"

var corsDefaultAllowedOrigins = []string{
	"http://localhost:5173",
	"http://localhost:5174",
	"http://127.0.0.1:5173",
	"http://127.0.0.1:5174",
}

var corsAllowedMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodDelete:  {},
	http.MethodPatch:   {},
	http.MethodOptions: {},
}

var corsAllowedHeaders = []string{
	"Accept",
	"Authorization",
	"Content-Type",
	"Idempotency-Key", // 会员写请求的幂等键，仍须通过原有来源、签名和身份校验。
	"Range",           // 私有 IM 媒体采用逐次鉴权的单段字节读取；Origin 仍由既有白名单校验。
	"X-API-Version",
	"X-Client-Type",
	"X-Client-Version",
	"X-Device-ID",
	"X-Language",
	"X-Request-ID",
	"X-Signature",
	"X-Timestamp",
}

var accessLogSampleRate = loadAccessLogSampleRate()

func loadAccessLogSampleRate() float64 {
	raw := strings.TrimSpace(os.Getenv(accessLogSampleRateEnv))
	if raw == "" {
		return 1.0
	}

	rate, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 1.0
	}
	if rate < 0 {
		return 0
	}
	if rate > 1 {
		return 1
	}

	return rate
}

func shouldWriteAccessLog(r *http.Request) bool {
	if accessLogSampleRate >= 1.0 {
		return true
	}
	if accessLogSampleRate <= 0 {
		return false
	}

	key := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if key == "" {
		key = r.Method + "|" + r.URL.Path + "|" + r.RemoteAddr
	}

	bucket := float64(fnv32aString(key)%10000) / 10000.0

	return bucket < accessLogSampleRate
}

func fnv32aString(value string) uint32 {
	var hash uint32 = 2166136261
	for i := 0; i < len(value); i++ {
		hash ^= uint32(value[i])
		hash *= 16777619
	}
	return hash
}

type hgAccessLogResponseWriter struct {
	http.ResponseWriter       // 底层连接，供 ResponseController 通过 Unwrap 查找流式能力。
	status              int   // 首次提交的 HTTP 状态，零表示尚未写头。
	bytes               int64 // 已写入响应体字节数。
}

func (w *hgAccessLogResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *hgAccessLogResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	w.bytes += int64(n)
	return n, err
}

func (w *hgAccessLogResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// HGResponseCommitted 供唯一响应出口查询是否已经写头，不能用于把半个响应改判成功。
func (w *hgAccessLogResponseWriter) HGResponseCommitted() bool { return w.status != 0 }

func (w *hgAccessLogResponseWriter) ReadFrom(reader io.Reader) (int64, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := io.Copy(w.ResponseWriter, reader)
	w.bytes += n
	return n, err
}

// HGWithAuditRoute 为动态私有接口设置可信路由模板；不改变 URL、路径参数或请求签名串。
func HGWithAuditRoute(r *http.Request, path string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), hgAuditRouteKey{}, path))
}

type hgAuditRouteKey struct{}

func hgAuditRoute(r *http.Request) string {
	if path, ok := r.Context().Value(hgAuditRouteKey{}).(string); ok {
		return path
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/scan/") {
		return "/api/v1/scan" // 根入口尚未匹配动态路由；扫描资源标识不进入访问日志。
	}
	return r.URL.Path
}

// AccessLogMiddleware 统一记录请求方法、路径、状态、响应大小、请求 ID 和耗时。
/* 记录：
请求 URL
HTTP Method
状态码
耗时
RequestID
IP

例如：
POST /api/video
status=200
cost=35ms
request_id=abc123
*/
func AccessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		loggedWriter := &hgAccessLogResponseWriter{ResponseWriter: w}
		next.ServeHTTP(loggedWriter, r)
		if !shouldWriteAccessLog(r) {
			return
		}
		status := loggedWriter.status
		if status == 0 {
			status = http.StatusOK
		}

		logHG.DebugFInfo(
			`%s: {"request_id":"%s", "method":"%s", "path":"%s", "status":%d, "bytes":%d, "cost_ms":%d}`,
			accessLogTag,
			UtilsPackage.GetTID(r.Context()),
			r.Method,
			hgAuditRoute(r),
			status,
			loggedWriter.bytes,
			time.Since(start).Milliseconds(),
		)
	})
}

// AccessLogInterceptor 兼容旧方法名。
func AccessLogInterceptor(next http.Handler) http.Handler {
	return AccessLogMiddleware(next)
}

// LoggerMiddleware 兼容旧方法名。
func LoggerMiddleware(next http.Handler) http.Handler {
	return AccessLogMiddleware(next)
}

// endregion
