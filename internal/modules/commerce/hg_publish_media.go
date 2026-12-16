package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	upload "MLC_GO/internal/pkg/upload"
	"MLC_GO/internal/response/hgerrors"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const hgProductImageBytes = 10 << 20 // 每张已选择的图片最多 10 MiB。

var hgImageWork = make(chan struct{}, 2) // 每进程限制同时解码和缩放的图片作业，满载返回可重试错误。

// HGCommerceImageInfo 是服务端测量的已授权图像信息，用于稳定布局与明确的 srcSet。
type HGCommerceImageInfo struct {
	Width    int            `json:"width"`              // 上传成品的实际像素宽度。
	Height   int            `json:"height"`             // 上传成品的实际像素高度。
	Variants map[int]string `json:"variants,omitempty"` // 实际像素宽度到已写入的同图衍生 URL。
}

type hgStoredCommerceImage struct {
	Info HGCommerceImageInfo `json:"info"` // 可从已发布商品曝光的安全媒体信息。
	Keys []string            `json:"keys"` // 同一上传生命周期的衍生对象键，仅内部清理读取。
}

type hgCommerceRendition struct {
	target *upload.UploadTarget // 分配的新对象地址，不复用覆盖历史资产。
	width  int                  // 衍生像素宽度。
	height int                  // 依据原图比例计算的像素高度。
}

// HGUploadProductImage 验证真实格式及解码预算，保留提交原图并另存受限衍生图。
func (s *HGMediaStore) HGUploadProductImage(ctx context.Context, user, purpose, ext string, reader io.Reader, size int64) (string, error) {
	switch purpose {
	case "product_main", "product_sku", "product_detail":
	default:
		return "", ErrHGInvalid
	}
	if user == "" || size <= 0 || size > hgProductImageBytes || s.uploader == nil ||
		(ext != "jpg" && ext != "jpeg" && ext != "png" && ext != "webp") {
		return "", ErrHGInvalid
	}
	select {
	case hgImageWork <- struct{}{}:
		defer func() { <-hgImageWork }()
	default:
		return "", hgerrors.New(hgerrors.HGCommonRateLimited)
	}
	raw, err := io.ReadAll(io.LimitReader(reader, size+1))
	if err != nil || int64(len(raw)) != size {
		return "", ErrHGInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	maxHeight := 8192
	if purpose == "product_detail" {
		maxHeight = 16384
	}
	if err != nil || !(format == ext || (format == "jpeg" && ext == "jpg")) ||
		cfg.Width < 1 || cfg.Width > 8192 || cfg.Height < 1 || cfg.Height > maxHeight ||
		int64(cfg.Width)*int64(cfg.Height) > 32000000 {
		return "", ErrHGInvalid
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return "", ErrHGInvalid
	}
	target, err := s.uploader.PrepareUploadTarget(purpose, ext)
	if err != nil {
		return "", ErrHGInvalid
	}
	media := hgStoredCommerceImage{Info: HGCommerceImageInfo{Width: cfg.Width, Height: cfg.Height, Variants: make(map[int]string)}}
	renditions := make([]hgCommerceRendition, 0, 3)
	for _, requested := range []int{160, 640, 1280} {
		width := min(requested, cfg.Width, max(1, 4096*cfg.Width/cfg.Height))
		if width >= cfg.Width || media.Info.Variants[width] != "" {
			continue
		}
		resized, err := s.uploader.HGPrepareProductVariant(target.FilePath, width)
		if err != nil {
			return "", err
		}
		media.Info.Variants[width] = resized.FileURL
		media.Keys = append(media.Keys, resized.FilePath)
		renditions = append(renditions, hgCommerceRendition{target: resized, width: width, height: max(1, width*cfg.Height/cfg.Width)})
	}
	if err = s.hgReserveProductImage(ctx, user, target, media); err != nil {
		return "", err
	}
	if hgFailedVariant, hgWriteErr := s.hgStoreProductImage(ctx, target, ext, raw, src, renditions); hgWriteErr != nil {
		// 保留登记并交给原有的未绑定图清理流程；中途已写入的对象也能安全重试回收。
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if errors.Is(hgWriteErr, upload.HGErrUploadObjectExists) {
			if hgFailedVariant < 0 {
				_, hgCleanupErr := s.db.ExecContext(cleanup, q.HGCommerceMediaRemovePendingSQL, target.FileURL, target.FileURL, user)
				return "", errors.Join(ErrHGConflict, hgCleanupErr)
			}
			// 写入按 Keys 顺序执行。冲突对象和其后尚未尝试的对象不属于本次清理。
			media.Keys = media.Keys[:hgFailedVariant]
			hgMeta, hgMarshalErr := json.Marshal(media)
			if hgMarshalErr != nil {
				return "", errors.Join(hgWriteErr, hgMarshalErr)
			}
			_, hgCleanupErr := s.db.ExecContext(cleanup, q.HGCommerceAbandonVariantCollisionSQL, hgMeta, target.FileURL, target.FileURL, user)
			return "", errors.Join(ErrHGConflict, hgCleanupErr)
		}
		_, cleanupErr := s.db.ExecContext(cleanup, q.HGCommerceAbandonProductImageSQL, target.FileURL, target.FileURL, user)
		return "", errors.Join(hgWriteErr, cleanupErr)
	}
	if err = hgExactlyOne(s.db.ExecContext(ctx, q.HGCommerceMediaReadySQL, target.FileURL, target.FileURL, user)); err != nil {
		// Ready 的提交结果可能未知，不能物理删除可能已经被下一次请求绑定的对象。
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, cleanupErr := s.db.ExecContext(cleanup, q.HGCommerceAbandonProductImageSQL, target.FileURL, target.FileURL, user)
		return "", errors.Join(err, cleanupErr)
	}
	return target.FileURL, nil
}

func (s *HGMediaStore) hgReserveProductImage(ctx context.Context, user string, target *upload.UploadTarget, meta hgStoredCommerceImage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var merchant string
	if err = tx.QueryRowContext(ctx, q.HGCommerceMerchantLockSQL, user).Scan(&merchant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHGForbidden
		}
		return err
	}
	var count int
	if err = tx.QueryRowContext(ctx, q.HGCommerceWorkspaceImageQuotaSQL, user).Scan(&count); err != nil {
		return err
	}
	if count >= hgPublishAssetMax {
		return ErrHGConflict
	}
	raw, _ := json.Marshal(meta)
	if _, err = tx.ExecContext(ctx, q.HGCommerceReserveProductImageSQL, user, target.FileURL, target.FilePath, raw); err != nil {
		return hgDBError(err)
	}
	return tx.Commit()
}

// hgStoreProductImage 返回写入失败的衍生图下标；原图写入失败返回 -1。
func (s *HGMediaStore) hgStoreProductImage(ctx context.Context, target *upload.UploadTarget, ext string, raw []byte, src image.Image, renditions []hgCommerceRendition) (int, error) {
	if err := s.uploader.UploadFromReaderToKeyContext(ctx, bytes.NewReader(raw), int64(len(raw)), target.FilePath, ext); err != nil {
		return -1, err
	}
	for hgIndex, imageSize := range renditions {
		if err := ctx.Err(); err != nil {
			return hgIndex, err
		}
		rect := image.Rect(0, 0, imageSize.width, imageSize.height)
		resized := image.NewRGBA(rect)
		draw.Draw(resized, rect, image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(resized, rect, src, src.Bounds(), draw.Over, nil)
		var encoded bytes.Buffer
		if err := jpeg.Encode(&encoded, resized, &jpeg.Options{Quality: 85}); err != nil {
			return hgIndex, err
		}
		if err := s.uploader.UploadFromReaderToKeyContext(ctx, &encoded, int64(encoded.Len()), imageSize.target.FilePath, "jpg"); err != nil {
			return hgIndex, err
		}
	}
	return 0, nil
}
