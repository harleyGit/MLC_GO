package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Utils "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
)

var hgSceneCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

var hgSceneModules = []string{"user", "shop", "merchant", "chat", "video", "comment", "dynamic", "support", "marketing", "notification", "operation", "system"}

// hgSceneOption 是登录客户端的场景协议，不暴露内部桶、键或安全配置。
type hgSceneOption struct {
	Purpose     string   `json:"value"`       // 稳定编码，供 init 的 purpose 使用。
	Name        string   `json:"label"`       // 显示名称。
	Module      string   `json:"module"`      // 所属模块编码。
	MIMEs       []string `json:"mimes"`       // 上传声明 MIME 白名单。
	MaxSize     int64    `json:"max"`         // 场景单文件上限，单位字节，仍受审核器单类型上限约束。
	Replaceable bool     `json:"replaceable"` // 规划是否允许替换，不构成业务授权。
	Enabled     bool     `json:"enabled"`     // 是否可申请新上传。
}

type hgSceneRecord struct {
	hgSceneOption
	Bucket      string `json:"bucket"`               // 规划目标桶，不改变当前私有隔离桶。
	Prefix      string `json:"object_prefix"`        // 规划前缀，不接受前端传入对象键。
	Visibility  string `json:"visibility"`           // 规划可见性，不构成对象读取权限。
	Multipart   bool   `json:"multipart"`            // 当前不支持分片，固定 false。
	Audit       bool   `json:"require_audit"`        // 当前必须审核，固定 true。
	DeleteGrace uint32 `json:"delete_grace_seconds"` // 规划解绑保护期，单位秒。
	Version     uint64 `json:"config_version"`       // 乐观锁版本，防止覆盖其他操作。
}

type hgScenePage[T any] struct {
	Items []T    `json:"items"`       // 当前页条目，不返回无界列表。
	Next  string `json:"next_cursor"` // 下一页起点；空表示最后一页。
}

type hgSceneValues struct {
	Name    string   `json:"label"`   // 非空显示名，最多 128 字符。
	MIMEs   []string `json:"mimes"`   // 非空的可审核 MIME 白名单。
	MaxSize int64    `json:"max"`     // 最大字节数，必须在审核能力内。
	Enabled *bool    `json:"enabled"` // 必填，false 仅禁止新申请。
}

type hgSceneCreate struct {
	hgSceneValues
	Purpose string `json:"purpose"` // 新建须使用 custom_ 前缀，不可复用已有或已删除的编码。
	Module  string `json:"module"`  // 只接受服务端允许的模块，创建后不可更改。
}

type hgSceneTarget struct {
	Purpose string `json:"purpose"`        // 操作目标的原始编码，不在编辑时重命名。
	Version uint64 `json:"config_version"` // 从列表或详情回填的当前版本。
}

type hgSceneUpdate struct {
	hgSceneTarget
	hgSceneValues
}

// hgSceneMIMERule 是管理端 GET /admin/scenes/rules 返回的 MIME 表单选项，不用于提交场景配置。
type hgSceneMIMERule struct {
	MIME  string `json:"mime_type"` // 服务端允许配置且审核器支持的标准 MIME，也是表单提交值。
	Label string `json:"label"`     // 中文展示名，只用于下拉框，不参与上传校验。
	Max   int64  `json:"max"`       // 此类型的最大字节数，包含内置场景硬上限。
}

// hgSceneMIMELabels 仅为审核器已支持的 MIME 提供中文展示名，不决定哪些类型可选。
var hgSceneMIMELabels = map[string]string{
	"application/pdf": "PDF 文档",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": "Word 文档（DOCX）",
	"application/zip": "ZIP 压缩包",
	"audio/aac":       "AAC 音频",
	"audio/mp4":       "MP4 音频（M4A）",
	"audio/mpeg":      "MP3 音频",
	"audio/ogg":       "OGG 音频",
	"image/jpeg":      "JPEG 图片",
	"image/png":       "PNG 图片",
	"image/webp":      "WebP 图片",
	"video/mp4":       "MP4 视频",
	"video/quicktime": "QuickTime 视频（MOV）",
}

type hgSceneInputError struct {
	message string // 只包含固定公开规则与服务端计算的限制，不包含底层错误。
}

func (e *hgSceneInputError) Error() string { return e.message }
func (e *hgSceneInputError) Unwrap() error { return HGErrInvalid }

// hgSceneSeeded 只接管已迁移的十个页面场景；其余既有内部用途保留原有后端行为。
func hgSceneSeeded(purpose string) bool {
	switch purpose {
	case "user_avatar", "user_cover", "product_main", "product_detail", "product_sku", "shop_logo",
		"video_cover", "video_source", "support_evidence", "marketing_poster":
		return true
	default:
		return false
	}
}

func hgSceneCustom(purpose string) bool {
	return strings.HasPrefix(purpose, "custom_") && len(purpose) > len("custom_") && hgSceneCode.MatchString(purpose)
}

func hgSceneMIMECap(purpose, mime string) int64 {
	limit := hgReviewerMIMELimits[mime]
	if purpose == "" || hgSceneCustom(purpose) {
		return limit
	}
	policy := hgPolicies[purpose]
	if policy.mimes[mime] == "" {
		return 0
	}
	return min(limit, policy.max)
}

// hgSceneMIMERules 从校验所用的同一白名单构造表单选项，不读场景数据或存储信息。
func hgSceneMIMERules(purpose string) ([]hgSceneMIMERule, error) {
	if purpose != "" && !hgSceneCustom(purpose) && !hgSceneSeeded(purpose) {
		return nil, HGErrInvalid
	}
	items := make([]hgSceneMIMERule, 0, len(hgReviewerMIMELimits))
	for _, mime := range slices.Sorted(maps.Keys(hgReviewerMIMELimits)) {
		if limit := hgSceneMIMECap(purpose, mime); limit > 0 {
			items = append(items, hgSceneMIMERule{MIME: mime, Label: hgSceneMIMELabels[mime], Max: limit})
		}
	}
	return items, nil
}

func hgSceneValidateValues(purpose string, values hgSceneValues) error {
	name := strings.TrimSpace(values.Name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) ||
		len(values.MIMEs) < 1 || len(values.MIMEs) > 16 || values.MaxSize < 1 || values.Enabled == nil {
		return HGErrInvalid
	}
	if !hgSceneCustom(purpose) && !hgSceneSeeded(purpose) {
		return HGErrInvalid
	}
	seen := make(map[string]bool, len(values.MIMEs))
	var limit int64
	for _, mime := range values.MIMEs {
		if mime == "image/pdf" {
			return &hgSceneInputError{message: "PDF 的 MIME 类型是 application/pdf，不是 image/pdf；若仅上传图片，请移除 PDF"}
		}
		if seen[mime] {
			return &hgSceneInputError{message: "文件 MIME 类型不能重复"}
		}
		mimeLimit := hgSceneMIMECap(purpose, mime)
		if mimeLimit == 0 {
			return &hgSceneInputError{message: "场景包含不支持的 MIME 类型，请从允许类型中选择"}
		}
		seen[mime] = true
		limit = max(limit, mimeLimit)
	}
	if values.MaxSize > limit {
		return &hgSceneInputError{message: fmt.Sprintf("所选文件类型的场景上限最多为 %d MiB，请降低文件大小上限", limit/(1<<20))}
	}
	return nil
}

func (s *HGService) hgValidateSceneUpload(ctx context.Context, req HGUploadRequest) error {
	if !hgSceneCustom(req.Purpose) {
		if _, _, err := hgValidateRequest(req); err != nil {
			return err
		}
		if !hgSceneSeeded(req.Purpose) {
			return nil
		}
	} else if !hgValidUploadFields(req) || req.Size < 1 || !hgReviewerSupportedMIME(req.MIME, req.Size) {
		return HGErrInvalid
	}
	var raw []byte
	var max int64
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := s.db.QueryRowContext(ctx, SQL.HGMediaSceneUploadSQL, req.Purpose).Scan(&raw, &max)
	if errors.Is(err, sql.ErrNoRows) {
		return HGErrInvalid
	}
	if err != nil {
		return err
	}
	var mimes []string
	if err = json.Unmarshal(raw, &mimes); err != nil {
		return err
	}
	if req.Size > max || !slices.Contains(mimes, req.MIME) {
		return HGErrInvalid
	}
	return nil
}

type hgSceneScanner interface {
	Scan(...any) error
}

func hgScanScene(row hgSceneScanner) (hgSceneRecord, error) {
	var scene hgSceneRecord
	var raw []byte
	err := row.Scan(&scene.Purpose, &scene.Module, &scene.Name, &scene.Bucket, &scene.Prefix, &raw, &scene.MaxSize,
		&scene.Visibility, &scene.Replaceable, &scene.Multipart, &scene.Audit, &scene.DeleteGrace, &scene.Enabled, &scene.Version)
	if err == nil {
		err = json.Unmarshal(raw, &scene.MIMEs)
	}
	return scene, err
}

func hgScanSceneOption(row hgSceneScanner) (hgSceneOption, error) {
	var item hgSceneOption
	var raw []byte
	err := row.Scan(&item.Purpose, &item.Name, &item.Module, &raw, &item.MaxSize, &item.Replaceable, &item.Enabled)
	if err == nil {
		err = json.Unmarshal(raw, &item.MIMEs)
	}
	return item, err
}

func hgReadScenePage[T any](rows *sql.Rows, limit int, scan func(hgSceneScanner) (T, error), purpose func(T) string) (hgScenePage[T], error) {
	defer rows.Close()
	page := hgScenePage[T]{Items: make([]T, 0, limit)}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return hgScenePage[T]{}, err
		}
		if len(page.Items) == limit {
			page.Next = purpose(page.Items[limit-1])
			break
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func (s *HGService) hgSceneOptions(ctx context.Context, module, cursor string, limit int) (hgScenePage[hgSceneOption], error) {
	query, args := SQL.HGMediaSceneOptionsSQL, []any{cursor, limit + 1}
	if module != "" {
		query, args = SQL.HGMediaSceneModuleOptionsSQL, append([]any{module}, args...)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return hgScenePage[hgSceneOption]{}, err
	}
	return hgReadScenePage(rows, limit, hgScanSceneOption, func(opt hgSceneOption) string { return opt.Purpose })
}

func (s *HGService) hgSceneList(ctx context.Context, module, cursor, prefix string, limit int) (hgScenePage[hgSceneRecord], error) {
	// ASCII 编码允许的字符均低于 '{'，形成可走索引的前缀范围，不用无界模糊查找。
	query, args := SQL.HGMediaSceneListSQL, []any{cursor, prefix, prefix + "{", limit + 1}
	if module != "" {
		query, args = SQL.HGMediaSceneModuleListSQL, append([]any{module}, args...)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return hgScenePage[hgSceneRecord]{}, err
	}
	return hgReadScenePage(rows, limit, hgScanScene, func(item hgSceneRecord) string { return item.Purpose })
}

func (s *HGService) hgSceneDetail(ctx context.Context, purpose string) (hgSceneRecord, error) {
	scene, err := hgScanScene(s.db.QueryRowContext(ctx, SQL.HGMediaSceneGetSQL, purpose))
	if errors.Is(err, sql.ErrNoRows) {
		err = HGErrNotFound
	}
	return scene, err
}

func (s *HGService) hgSceneCreate(ctx context.Context, actor string, req hgSceneCreate) error {
	if !hgSceneCustom(req.Purpose) || !slices.Contains(hgSceneModules, req.Module) {
		return HGErrInvalid
	}
	if err := hgSceneValidateValues(req.Purpose, req.hgSceneValues); err != nil {
		return err
	}
	raw, err := json.Marshal(req.MIMEs)
	if err != nil {
		return err
	}
	return s.hgSceneWrite(ctx, actor, "create", req.Purpose, SQL.HGMediaSceneCreateSQL,
		req.Purpose, req.Module, strings.TrimSpace(req.Name), "upload/"+req.Purpose, string(raw), req.MaxSize, *req.Enabled)
}

func (s *HGService) hgSceneUpdate(ctx context.Context, actor string, req hgSceneUpdate) error {
	if req.Version == 0 {
		return HGErrInvalid
	}
	if err := hgSceneValidateValues(req.Purpose, req.hgSceneValues); err != nil {
		return err
	}
	raw, err := json.Marshal(req.MIMEs)
	if err != nil {
		return err
	}
	return s.hgSceneWrite(ctx, actor, "update", req.Purpose, SQL.HGMediaSceneUpdateSQL,
		strings.TrimSpace(req.Name), string(raw), req.MaxSize, *req.Enabled, req.Purpose, req.Version)
}

func (s *HGService) hgSceneDelete(ctx context.Context, actor string, req hgSceneTarget) error {
	if req.Version == 0 || !hgSceneSeeded(req.Purpose) && !hgSceneCustom(req.Purpose) {
		return HGErrInvalid
	}
	return s.hgSceneWrite(ctx, actor, "delete", req.Purpose, SQL.HGMediaSceneDeleteSQL, req.Purpose, req.Version)
}

func (s *HGService) hgSceneWrite(ctx context.Context, actor, action, purpose, query string, args ...any) error {
	if actor == "" || len(actor) > 64 {
		return HGErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, query, args...)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return HGErrConflict
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return HGErrConflict
	}
	trace := Utils.From(ctx)
	if trace == "" || len(trace) > 64 {
		trace = Utils.GenerateTID()
	}
	if _, err = tx.ExecContext(ctx, SQL.HGInsertIAMAudit, actor, "media.scene."+action, "media_scene", purpose, trace, nil); err != nil {
		return err
	}
	return tx.Commit()
}
