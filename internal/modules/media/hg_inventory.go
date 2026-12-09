package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// HGInventoryItem 是管理端元数据盘点协议；旧来源只报告记录，不授予对象读取、引用或迁移权限。
type HGInventoryItem struct {
	Source        string `json:"source"`                            // new 或 legacy_* 来源；每一来源独立按主键倒序分页。
	ID            string `json:"id"`                                // 来源内主键（新资源 UUID、旧 IM 十六进制 ID 或旧表数字 ID），不可用于跨来源操作。
	Kind          string `json:"kind"`                              // image/video/audio/file；由 MIME 或旧来源分类，不代表审核通过。
	Purpose       string `json:"purpose"`                           // 新媒体实际业务用途；旧来源继续返回历史 legacy_* 标记，保持协议兼容。
	Scene         string `json:"scene"`                             // 盘点场景，可作为 purpose 筛选值；旧来源映射为可比较的业务场景，不构成上传权限。
	MIME          string `json:"mime_type"`                         // 声明 MIME；旧头像/商品没有此字段时为空，不能据此预览。
	Size          uint64 `json:"file_size"`                         // 已登记字节数；旧头像/商品未知时为零，不表示空文件。
	Status        string `json:"status"`                            // 新媒体状态或 legacy: 原来源状态；旧状态绝不等同新媒体 ready。
	OwnedByMe     bool   `json:"owned_by_me,omitempty"`             // 本人新资源、当前头像、登记的旧商城图或旧 IM 附件为真；不授予权限。
	FileName      string `json:"file_name,omitempty"`               // 仅本人当前头像的系统上传文件名；外链或未识别路径省略，不含 URL。
	UndoUntil     int64  `json:"undo_until_ms,omitempty"`           // 管理删除的撤销截止 Unix 毫秒；不适用或已过期时不返回。
	DeletePending bool   `json:"deletion_pending,omitempty"`        // 已预约管理删除；相同资源在宽限期内仍使用原审核/业务状态。
	Reference     string `json:"reference_status"`                  // referenced 已关联业务、unreferenced 未见权威引用、unknown 无法确认；不代表可删除。
	LegacyIMReady bool   `json:"legacy_im_cleanup_ready,omitempty"` // 旧 IM 已封存且无活跃上传或审核；仍须检查归属和环境。
}

// HGInventoryPage 按固定来源顺序逐来源主键倒序游标分页；next_cursor 为空表示已遍历已知来源。
type HGInventoryPage struct {
	Items               []HGInventoryItem `json:"items"`                                   // 最多 50 条；仅含只读非敏感元数据。
	NextCursor          string            `json:"next_cursor"`                             // 绑定种类、场景、来源序号与上次主键；变更任一筛选必须回到首页。
	PreviewOn           bool              `json:"preview_available"`                       // 服务端是否配置新媒体封存读取身份；不代表当前管理员获授权。
	AvatarPreviewOn     bool              `json:"avatar_preview_available"`                // 旧头像预览入口已注册，独立于封存读取，不代表权限或文件存在。
	LegacyImageDeleteOn bool              `json:"legacy_image_delete_available,omitempty"` // 已启用受控旧商城图片清理，不代表所有来源可删。
	LegacyIMDeleteOn    bool              `json:"legacy_im_delete_available,omitempty"`    // 已配置隔离旧 IM 清理存储，实际成功仍须确认对象已清除。
	DeleteOn            bool              `json:"delete_available"`                        // 服务端是否启用后台清理；不代表单个资源可以删除。
}

// 前五个序号已用于无场景的旧游标；新来源只追加，不能插入或重排。
const (
	hgInventoryNew = iota
	hgInventoryMall
	hgInventoryVideo
	hgInventoryAvatar
	hgInventoryIM
	hgInventoryCommerce
	hgInventoryCategory
)

var hgInventorySources = [...]string{
	hgInventoryNew:      "new",
	hgInventoryMall:     "legacy_mall",
	hgInventoryVideo:    "legacy_video",
	hgInventoryAvatar:   "legacy_avatar",
	hgInventoryIM:       "legacy_im",
	hgInventoryCommerce: "legacy_commerce",
	hgInventoryCategory: "legacy_commerce_category",
}

// 旧来源只有可从存储契约确定的用途；不会根据 URL、SKU 引用或当前可用场景推测原上传用途。
var hgInventoryLegacyScenes = [...]struct {
	kind  string // 固定文件种类；空表示该来源的种类来自资源自身。
	scene string // 可用于盘点的业务场景；空表示由资源自身的元数据确定。
}{
	hgInventoryMall:     {"image", "product_main"},
	hgInventoryVideo:    {"video", "video_source"},
	hgInventoryAvatar:   {"image", "user_avatar"},
	hgInventoryCommerce: {"image", "product_main"},
	hgInventoryCategory: {"image", "category_image"},
}

var hgInventoryIMScenes = map[string]string{"image": "chat_image", "video": "chat_video", "audio": "chat_audio", "file": "chat_file"}

type hgInventoryFilter struct {
	kind       string // 空为全部；非空只能为 image/video/audio/file。
	purpose    string // 空为全部；非空为最长 32 字节的场景编码，历史场景仍可查询。
	sceneAware bool   // HTTP 显式传 purpose（含空值）启用新增商城来源；旧客户端不识别新增的 source 枚举。
}

func hgInventoryKindValid(kind string) bool {
	return kind == "" || kind == "image" || kind == "video" || kind == "audio" || kind == "file"
}

func (f hgInventoryFilter) valid() bool {
	return hgInventoryKindValid(f.kind) && (f.purpose == "" || hgSceneCode.MatchString(f.purpose))
}

// sourceKind 在访问 SQL 前跳过不相干的来源；旧 IM 的场景限定到同一种类索引。
func (f hgInventoryFilter) sourceKind(source int) (string, bool) {
	if source == hgInventoryNew {
		return f.kind, true
	}
	if source == hgInventoryIM {
		if f.purpose == "" {
			return f.kind, true
		}
		for kind, purpose := range hgInventoryIMScenes {
			if purpose == f.purpose && (f.kind == "" || f.kind == kind) {
				return kind, true
			}
		}
		return "", false
	}
	if source >= hgInventoryCommerce && !f.sceneAware && f.purpose == "" {
		return "", false
	}
	legacy := hgInventoryLegacyScenes[source]
	return legacy.kind, (f.kind == "" || f.kind == legacy.kind) && (f.purpose == "" || f.purpose == legacy.scene)
}

func (f hgInventoryFilter) cursorPrefix() string {
	if f.purpose == "" && !f.sceneAware {
		return f.kind + ":"
	}
	return f.kind + ":" + f.purpose + ":"
}

func (f hgInventoryFilter) decodeCursor(raw string) (int, string, error) {
	if raw == "" {
		return hgInventoryNew, "", nil
	}
	if len(raw) > 90 {
		return 0, "", HGErrInvalid
	}
	rest, matches := strings.CutPrefix(raw, f.cursorPrefix())
	sourceText, id, found := strings.Cut(rest, ":")
	if !matches || !found {
		return 0, "", HGErrInvalid
	}
	source, err := strconv.Atoi(sourceText)
	if err != nil || source < 0 || source >= len(hgInventorySources) || strconv.Itoa(source) != sourceText {
		return 0, "", HGErrInvalid
	}
	if _, enabled := f.sourceKind(source); !enabled {
		return 0, "", HGErrInvalid
	}
	switch source {
	case hgInventoryNew:
		if uuid.Validate(id) != nil || strings.ToLower(id) != id {
			return 0, "", HGErrInvalid
		}
	case hgInventoryIM:
		decoded, decodeErr := hex.DecodeString(id)
		if decodeErr != nil || len(decoded) != 16 || strings.ToUpper(id) != id {
			return 0, "", HGErrInvalid
		}
	default:
		n, parseErr := strconv.ParseUint(id, 10, 64)
		if parseErr != nil || n == 0 || strconv.FormatUint(n, 10) != id {
			return 0, "", HGErrInvalid
		}
	}
	return source, id, nil
}

// HGInventory 保留按种类盘点的内部入口；权限由 HTTP 路由上的 media:inventory:read 与活动管理员校验。
func (s *HGService) HGInventory(ctx context.Context, kind, cursor string, limit int) (HGInventoryPage, error) {
	return s.hgInventoryForActor(ctx, "", hgInventoryFilter{kind: kind}, cursor, limit)
}

// 仅盘点新旧元数据；失败时不返回部分来源。各来源不访问对象内容，也不从 URL 推测可见性。
func (s *HGService) hgInventoryForActor(ctx context.Context, actor string, filter hgInventoryFilter, cursor string, limit int) (HGInventoryPage, error) {
	page := HGInventoryPage{Items: []HGInventoryItem{}}
	if s == nil || s.db == nil || !filter.valid() || limit < 1 || limit > 50 {
		return page, HGErrInvalid
	}
	page.PreviewOn, page.DeleteOn = s.previewRead != nil, s.sealed != nil
	page.AvatarPreviewOn = true // 两种媒体路由组均注册站内头像预览。
	page.LegacyImageDeleteOn = s.hgLegacyImages != nil
	page.LegacyIMDeleteOn = s.hgLegacyIMCleanup != nil
	source, bound, err := filter.decodeCursor(cursor)
	if err != nil {
		return page, err
	}
	for ; source < len(hgInventorySources) && len(page.Items) <= limit; source++ {
		kind, enabled := filter.sourceKind(source)
		if !enabled {
			continue
		}
		found, queryErr := s.hgInventorySource(ctx, source, actor, kind, filter.purpose, bound, limit+1-len(page.Items))
		if queryErr != nil {
			return HGInventoryPage{}, queryErr
		}
		page.Items = append(page.Items, found...)
		bound = ""
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		for index, name := range hgInventorySources {
			if name == last.Source {
				page.NextCursor = filter.cursorPrefix() + strconv.Itoa(index) + ":" + last.ID
				break
			}
		}
		page.Items = page.Items[:limit]
	}
	if s.hgInventoryReferenceChecks {
		if err = s.hgAnnotateInventoryRemoval(ctx, page.Items); err != nil {
			return HGInventoryPage{}, err
		}
		s.hgAnnotateInventoryReferences(ctx, actor, page.Items)
	}
	return page, nil
}

// hgAnnotateInventoryRemoval 批量点查本页的复合键，不影响按原来源分页，也不引入资产逐条查询。
func (s *HGService) hgAnnotateInventoryRemoval(hgCtx context.Context, hgItems []HGInventoryItem) error {
	if s.hgLocalRemovalScope == "" || len(hgItems) == 0 {
		return nil
	}
	hgArgs := make([]any, 0, len(hgItems)*2)
	hgPositions := make(map[string]int, len(hgItems))
	for hgIndex, hgItem := range hgItems {
		if hgItem.Source == "legacy_avatar" || hgItem.Source == "legacy_video" {
			continue
		}
		hgPositions[hgItem.Source+":"+hgItem.ID] = hgIndex
		hgArgs = append(hgArgs, hgItem.Source, hgItem.ID)
	}
	if len(hgArgs) == 0 {
		return nil
	}
	hgRows, hgErr := s.db.QueryContext(hgCtx, SQL.HGMediaRemovalPageSQL+strings.Repeat("(?,?),", len(hgArgs)/2-1)+"(?,?)"+SQL.HGMediaRemovalPageEnd, hgArgs...)
	if hgErr != nil {
		return hgErr
	}
	defer hgRows.Close()
	for hgRows.Next() {
		var hgSource, hgID string
		var hgDeadline sql.NullInt64
		if hgErr = hgRows.Scan(&hgSource, &hgID, &hgDeadline); hgErr != nil {
			return hgErr
		}
		if hgIndex, hgFound := hgPositions[hgSource+":"+hgID]; hgFound {
			hgItems[hgIndex].DeletePending = true
			hgItems[hgIndex].UndoUntil = hgDeadline.Int64
		}
	}
	return hgRows.Err()
}

func (s *HGService) hgInventorySource(ctx context.Context, source int, actor, kind, purpose, bound string, limit int) ([]HGInventoryItem, error) {
	var query string
	args := []any{}
	// BIGINT 游标以数值类型绑定，避免列与文本参数比较时的隐式转换。
	var numericBound uint64
	if bound != "" && source != hgInventoryNew && source != hgInventoryIM {
		var err error
		numericBound, err = strconv.ParseUint(bound, 10, 64)
		if err != nil {
			return nil, HGErrInvalid
		}
	}
	switch source {
	case hgInventoryNew:
		args = append(args, actor)
		switch {
		case purpose != "" && kind != "":
			query = SQL.HGMediaInventoryPurposeKindFirstSQL
			args = append(args, purpose, kind)
			if bound != "" {
				query = SQL.HGMediaInventoryPurposeKindNextSQL
				args = append(args, bound)
			}
		case purpose != "":
			query = SQL.HGMediaInventoryPurposeFirstSQL
			args = append(args, purpose)
			if bound != "" {
				query = SQL.HGMediaInventoryPurposeNextSQL
				args = append(args, bound)
			}
		case kind == "":
			query = SQL.HGMediaInventoryNewAllFirstSQL
			if bound != "" {
				query = SQL.HGMediaInventoryNewAllSQL
				args = append(args, bound)
			}
		default:
			query = SQL.HGMediaInventoryNewKindFirstSQL
			args = append(args, kind)
			if bound != "" {
				query = SQL.HGMediaInventoryNewKindSQL
				args = append(args, bound)
			}
		}
	case hgInventoryMall:
		query = SQL.HGMediaInventoryMallFirstSQL
		if bound != "" {
			query = SQL.HGMediaInventoryMallSQL
			args = append(args, numericBound)
		}
	case hgInventoryVideo:
		query = SQL.HGMediaInventoryVideoFirstSQL
		if bound != "" {
			query = SQL.HGMediaInventoryVideoSQL
			args = append(args, numericBound)
		}
	case hgInventoryAvatar:
		query = SQL.HGMediaInventoryAvatarFirstSQL
		args = append(args, actor)
		if bound != "" {
			query = SQL.HGMediaInventoryAvatarSQL
			args = append(args, numericBound)
		}
	case hgInventoryCommerce:
		query = SQL.HGMediaInventoryCommerceFirstSQL
		if bound != "" {
			query = SQL.HGMediaInventoryCommerceSQL
			args = append(args, numericBound)
		}
	case hgInventoryCategory:
		query = SQL.HGMediaInventoryCategoryFirstSQL
		if bound != "" {
			query = SQL.HGMediaInventoryCategorySQL
			args = append(args, numericBound)
		}
	case hgInventoryIM:
		if kind == "" {
			query = SQL.HGMediaInventoryIMAllFirstSQL
			if bound != "" {
				query = SQL.HGMediaInventoryIMAllSQL
				args = append(args, bound)
			}
		} else {
			query = SQL.HGMediaInventoryIMKindFirstSQL
			args = append(args, kind)
			if bound != "" {
				query = SQL.HGMediaInventoryIMKindSQL
				args = append(args, bound)
			}
		}
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGInventoryItem, 0, limit)
	for rows.Next() {
		item, scanErr := hgScanInventoryRow(rows, source)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func hgScanInventoryRow(rows *sql.Rows, source int) (HGInventoryItem, error) {
	item := HGInventoryItem{Source: hgInventorySources[source], Reference: hgInventoryReferenceUnknown}
	var id uint64
	var status string
	switch source {
	case hgInventoryNew:
		var undoUntil sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Purpose, &item.MIME, &item.Size, &item.Status, &item.OwnedByMe, &undoUntil); err != nil {
			return item, err
		}
		item.UndoUntil = undoUntil.Int64
		item.Kind = hgInventoryMIMEKind(item.MIME)
		item.Scene = item.Purpose
		return item, nil
	case hgInventoryVideo:
		if err := rows.Scan(&id, &item.MIME, &item.Size, &status); err != nil {
			return item, err
		}
	case hgInventoryAvatar:
		var hgOwnedAvatarURL sql.NullString // SQL 只返回本人头像引用，非本人为 NULL。
		if err := rows.Scan(&id, &hgOwnedAvatarURL); err != nil {
			return item, err
		}
		item.OwnedByMe = hgOwnedAvatarURL.Valid
		if item.OwnedByMe {
			item.FileName = hgLegacyAvatarFileName(hgOwnedAvatarURL.String)
		}
		item.Reference = hgInventoryReferenced // 盘点头像来自 users 当前引用，不是历史文件登记。
		status = "unverified"                  // 用户资料持有头像，不表示隔离审核已完成。
	case hgInventoryIM:
		if err := rows.Scan(&item.ID, &item.Kind, &item.MIME, &item.Size, &status); err != nil {
			return item, err
		}
		item.Scene = hgInventoryIMScenes[item.Kind]
	default:
		var code int // 图片表的内部状态编号只按原值展示，不等同新媒体状态。
		if err := rows.Scan(&id, &code); err != nil {
			return item, err
		}
		status = strconv.Itoa(code)
	}
	if source != hgInventoryIM {
		item.ID = strconv.FormatUint(id, 10)
		item.Kind, item.Scene = hgInventoryLegacyScenes[source].kind, hgInventoryLegacyScenes[source].scene
	}
	item.Purpose, item.Status = item.Source, "legacy:"+status
	return item, nil
}

func hgInventoryMIMEKind(mime string) string {
	for _, kind := range []string{"image", "video", "audio"} {
		if strings.HasPrefix(mime, kind+"/") {
			return kind
		}
	}
	return "file"
}
