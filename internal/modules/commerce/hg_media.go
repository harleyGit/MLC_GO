package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	upload "MLC_GO/internal/pkg/upload"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"
)

// HGMediaStore 使用独立 commerce_media 管理上传、归属、绑定与未用图片删除。
type HGMediaStore struct {
	db       *sql.DB          // 与商品创建事务共用的 MySQL 连接池。
	uploader *upload.Uploader // 沿用已配置的对象存储及内容魔数验证。
}

// HGNewMediaStore 只装配媒体依赖，不创建资源或执行迁移。
func HGNewMediaStore(db *sql.DB, uploader *upload.Uploader) *HGMediaStore {
	return &HGMediaStore{db: db, uploader: uploader}
}

// HGUpload 在短事务占用本人额度，对象写入位于事务之外，失败时尽力清理占位及对象。
func (s *HGMediaStore) HGUpload(ctx context.Context, user, ext string, reader io.Reader, size int64) (string, error) {
	if user == "" || size <= 0 || size > 5<<20 || !map[string]bool{"jpg": true, "jpeg": true, "png": true, "webp": true}[ext] {
		return "", ErrHGInvalid
	}
	target, err := s.uploader.PrepareUploadTarget("commerce_product", ext)
	if err != nil {
		return "", ErrHGInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var merchant string
	if err = tx.QueryRowContext(ctx, q.HGCommerceMerchantLockSQL, user).Scan(&merchant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrHGForbidden
		}
		return "", err
	}
	var count int
	if err = tx.QueryRowContext(ctx, q.HGCommerceMediaCountSQL, user).Scan(&count); err != nil {
		return "", err
	}
	if count >= 20 {
		return "", ErrHGConflict
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceMediaReserveSQL, user, target.FileURL, target.FilePath); err != nil {
		return "", hgDBError(err)
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(cleanup, q.HGCommerceMediaRemovePendingSQL, target.FileURL, target.FileURL, user)
	}()
	if err = s.uploader.UploadFromReaderToKeyContext(ctx, reader, size, target.FilePath, ext); err != nil {
		if errors.Is(err, upload.HGErrUploadObjectExists) {
			return "", ErrHGConflict
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.uploader.DeleteFileContext(cleanup, target.FilePath)
		return "", ErrHGInvalid
	}
	if err = hgExactlyOne(s.db.ExecContext(ctx, q.HGCommerceMediaReadySQL, target.FileURL, target.FileURL, user)); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.uploader.DeleteFileContext(cleanup, target.FilePath)
		return "", err
	}
	return target.FileURL, nil
}

// HGUploadCategory 审核员的类目图片与商家商品图片分别计额和绑定；对象上传在短事务之外。
// 调用方须先完成 IAM 审核权限检查；孤儿待绑定图片每管理员最多 20 张。
func (s *HGMediaStore) HGUploadCategory(ctx context.Context, user, ext string, reader io.Reader, size int64) (string, error) {
	if user == "" || size <= 0 || size > 5<<20 || !map[string]bool{"jpg": true, "jpeg": true, "png": true, "webp": true}[ext] {
		return "", ErrHGInvalid
	}
	target, err := s.uploader.PrepareUploadTarget("commerce_category", ext)
	if err != nil {
		return "", ErrHGInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, q.HGCommerceCategoryMediaQuotaSeedSQL, user); err != nil {
		return "", err
	}
	var lockedUser string
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryMediaQuotaLockSQL, user).Scan(&lockedUser); err != nil {
		return "", err
	}
	var count int
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryMediaCountSQL, user).Scan(&count); err != nil {
		return "", err
	}
	if count >= 20 {
		return "", ErrHGConflict
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceCategoryMediaReserveSQL, user, target.FileURL, target.FilePath); err != nil {
		return "", hgDBError(err)
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(cleanup, q.HGCommerceCategoryMediaRemovePendingSQL, target.FileURL, target.FileURL, user)
	}()
	if err = s.uploader.UploadFromReaderToKeyContext(ctx, reader, size, target.FilePath, ext); err != nil {
		if errors.Is(err, upload.HGErrUploadObjectExists) {
			return "", ErrHGConflict
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.uploader.DeleteFileContext(cleanup, target.FilePath)
		return "", ErrHGInvalid
	}
	if err = hgExactlyOne(s.db.ExecContext(ctx, q.HGCommerceCategoryMediaReadySQL, target.FileURL, target.FileURL, user)); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.uploader.DeleteFileContext(cleanup, target.FilePath)
		return "", err
	}
	return target.FileURL, nil
}

// HGUnusedCategoryImages 返回本人未绑定的类目图片，供失败续编或释放上传配额。
func (s *HGMediaStore) HGUnusedCategoryImages(ctx context.Context, user string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q.HGCommerceCategoryMediaUnusedSQL, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	urls := make([]string, 0, 20)
	for rows.Next() {
		var url string
		if err = rows.Scan(&url); err != nil {
			return nil, err
		}
		urls = append(urls, url)
	}
	return urls, rows.Err()
}

// HGDeleteUnusedCategoryImage 仅允许上传者删除未绑定的类目图片，存储结果未知时保留删除中供重试。
func (s *HGMediaStore) HGDeleteUnusedCategoryImage(ctx context.Context, user, url string) error {
	if user == "" || url == "" || len(url) > 1024 {
		return ErrHGInvalid
	}
	if err := hgExactlyOne(s.db.ExecContext(ctx, q.HGCommerceCategoryMediaClaimDeleteSQL, url, url, user)); err != nil && !errors.Is(err, ErrHGConflict) {
		return err
	}
	var key string
	if err := s.db.QueryRowContext(ctx, q.HGCommerceCategoryMediaKeySQL, url, url, user).Scan(&key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHGConflict
		}
		return err
	}
	if err := s.uploader.DeleteFileContext(ctx, key); err != nil {
		// 另一个清理请求可能已删原图，不能恢复成可挂接状态。
		return err
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return hgExactlyOne(s.db.ExecContext(cleanup, q.HGCommerceCategoryMediaFinishDeleteSQL, url, url, user))
}

// HGUnused 返回本人尚未绑定图片；工作台使用独立有界视图兼容更多媒体。
func (s *HGMediaStore) HGUnused(ctx context.Context, user string, workspace ...bool) ([]string, error) {
	if user == "" {
		return nil, ErrHGForbidden
	}
	query := q.HGCommerceMediaUnusedSQL
	if len(workspace) != 0 && workspace[0] {
		query = q.HGCommerceWorkspaceUnusedImagesSQL
	}
	rows, err := s.db.QueryContext(ctx, query, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	urls := make([]string, 0, 20)
	for rows.Next() {
		var url string
		if err = rows.Scan(&url); err != nil {
			return nil, err
		}
		urls = append(urls, url)
	}
	return urls, rows.Err()
}

// HGUnusedImage 是商家未使用商品图管理页的展示数据，仅返回可公开的图片信息。
type HGUnusedImage struct {
	ID        string               `json:"id"`                  // commerce_media.id 的十进制字符串，避免浏览器整数精度丢失。
	ImageURL  string               `json:"imageURL"`            // 原图 URL，清理时由服务端重新校验归属和状态。
	CreatedAt time.Time            `json:"createdAt"`           // 登记时间，UTC 毫秒精度。
	UpdatedAt *time.Time           `json:"updatedAt"`           // 最近变更时间，UTC 毫秒精度；历史记录无更新时间时为 null。
	Deleting  bool                 `json:"deleting"`            // true 表示删除中，可重试清理；false 表示可绑定。
	ImageInfo *HGCommerceImageInfo `json:"imageInfo,omitempty"` // 原图尺寸及衍生 URL；旧图或删除中的图片省略。
}

// HGUnusedImagePage 对应未使用图片接口的 view=page，按登记 ID 倒序返回。
type HGUnusedImagePage struct {
	List       []HGUnusedImage `json:"list"`       // 本人未绑定图片，每页最多 20 张，空页为 []。
	NextCursor string          `json:"nextCursor"` // 末行 ID 的十进制字符串；末页为空。
	HasMore    bool            `json:"hasMore"`    // 是否存在下一页。
}

// HGUnusedPage 只读取本人未绑定的图片。旧的选图接口仍通过 HGUnused 返回 URL 数组。
func (s *HGMediaStore) HGUnusedPage(ctx context.Context, user, cursor string) (HGUnusedImagePage, error) {
	if user == "" {
		return HGUnusedImagePage{}, ErrHGForbidden
	}
	hgAfter, err := hgCursor(cursor)
	if err != nil {
		return HGUnusedImagePage{}, err
	}
	hgRows, err := s.db.QueryContext(ctx, q.HGCommerceMediaUnusedPageSQL, user, hgAfter)
	if err != nil {
		return HGUnusedImagePage{}, err
	}
	defer hgRows.Close()
	const hgPageSize = 20 // SQL 多读一条判断是否有下一页。
	hgPage := HGUnusedImagePage{List: make([]HGUnusedImage, 0, hgPageSize)}
	for hgRows.Next() {
		if len(hgPage.List) == hgPageSize {
			hgPage.HasMore = true
			hgPage.NextCursor = hgPage.List[hgPageSize-1].ID
			break
		}
		var hgItem HGUnusedImage
		var hgID uint64
		var hgStatus int
		var hgUpdatedMS sql.NullInt64
		var hgMeta []byte
		if err = hgRows.Scan(&hgID, &hgItem.ImageURL, &hgStatus, &hgItem.CreatedAt, &hgUpdatedMS, &hgMeta); err != nil {
			return HGUnusedImagePage{}, err
		}
		hgItem.ID = strconv.FormatUint(hgID, 10)
		hgItem.Deleting = hgStatus == 3
		if hgUpdatedMS.Valid {
			hgUpdated := time.UnixMilli(hgUpdatedMS.Int64).UTC()
			hgItem.UpdatedAt = &hgUpdated
		}
		if !hgItem.Deleting && len(hgMeta) > 0 {
			var hgImage hgStoredCommerceImage
			if err = json.Unmarshal(hgMeta, &hgImage); err != nil {
				return HGUnusedImagePage{}, err
			}
			// 只投影公开信息，存储键和失败上传的衍生地址均不出库。
			hgItem.ImageInfo = &hgImage.Info
		}
		hgPage.List = append(hgPage.List, hgItem)
	}
	if err = hgRows.Err(); err != nil {
		return HGUnusedImagePage{}, err
	}
	return hgPage, nil
}

// HGDeleteUnused 按图片 URL 哈希及本人身份抢占删除权；已绑定图片不会被清理。
func (s *HGMediaStore) HGDeleteUnused(ctx context.Context, user, url string) error {
	if user == "" || url == "" || len(url) > 1024 {
		return ErrHGInvalid
	}
	// 已进入删除中的图片可安全重试：重复删对象由存储层按不存在视为成功。
	if err := hgExactlyOne(s.db.ExecContext(ctx, q.HGCommerceMediaClaimDeleteSQL, url, url, user)); err != nil && !errors.Is(err, ErrHGConflict) {
		return err
	}
	var key string
	var meta []byte
	if err := s.db.QueryRowContext(ctx, q.HGCommerceMediaKeySQL, url, url, user).Scan(&key, &meta); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHGConflict
		}
		return err
	}
	if len(meta) != 0 {
		var image hgStoredCommerceImage
		if err := json.Unmarshal(meta, &image); err != nil {
			return err
		}
		for _, derivative := range image.Keys {
			if err := s.uploader.DeleteFileContext(ctx, derivative); err != nil {
				return err
			}
		}
	}
	if err := s.uploader.DeleteFileContext(ctx, key); err != nil {
		// 保留删除中以识别“文件已删除但响应丢失”的幂等重试。
		return err
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return hgExactlyOne(s.db.ExecContext(cleanup, q.HGCommerceMediaFinishDeleteSQL, url, url, user))
}
