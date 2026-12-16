package HGUploadPackage

import (
	"fmt"
	"path"
	"sync"

	HGConfig "MLC_GO/internal/pkg/config"
	"MLC_GO/internal/pkg/media"
)

var hgImageNaming = sync.OnceValues(func() (*media.HGMediaKeyGenerator, error) {
	hgNode, hgErr := HGConfig.HGGetIDGeneratorWorkerID()
	if hgErr != nil {
		return nil, hgErr
	}
	return media.HGNewMediaKeyGenerator(hgNode)
})

// HGInitImageNaming 在环境加载后初始化进程共用的图片命名节点。
func HGInitImageNaming() error {
	_, hgErr := hgImageNaming()
	return hgErr
}

var hgLegacyImagePurposes = map[string]string{
	HGAvatarUploadDir:   "user_avatar",
	"cover":             "video_cover",
	"video_comment":     "comment_image",
	"mall_product":      "product_main",
	"commerce_product":  "product_main",
	"commerce_category": "product_category",
}

// PrepareUploadTarget 分配服务端图片键和 URL，不执行存储 I/O。moduleName 支持原上传模块或标准用途。
func (u *Uploader) PrepareUploadTarget(moduleName, ext string) (*UploadTarget, error) {
	ext = normalizeExt(ext)
	if !u.isAllowedType(ext) {
		return nil, fmt.Errorf("file type %s not allowed", ext)
	}
	hgPurpose := moduleName
	if hgMapped, hgOK := hgLegacyImagePurposes[moduleName]; hgOK {
		hgPurpose = hgMapped
	}
	hgGenerator, hgErr := hgImageNaming()
	if hgErr != nil {
		return nil, hgErr
	}
	hgKey, hgErr := hgGenerator.Generate(hgPurpose, getContentType(ext))
	if hgErr != nil {
		return nil, hgErr
	}
	return &UploadTarget{FileName: hgKey.FileName, FilePath: hgKey.ObjectKey, FileURL: u.storage.GetURL(hgKey.ObjectKey)}, nil
}

// HGPrepareProductVariant 从已分配的商品原图键派生 JPEG 目标，不再次发号。
func (u *Uploader) HGPrepareProductVariant(hgOriginalKey string, hgWidth int) (*UploadTarget, error) {
	hgKey, hgErr := media.HGProductVariantKey(hgOriginalKey, hgWidth)
	if hgErr != nil {
		return nil, hgErr
	}
	return &UploadTarget{FileName: path.Base(hgKey), FilePath: hgKey, FileURL: u.storage.GetURL(hgKey)}, nil
}
