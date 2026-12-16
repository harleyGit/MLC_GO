package media

import (
	HGConfig "MLC_GO/internal/pkg/config"
	HGMediaKey "MLC_GO/internal/pkg/media"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGUpload "MLC_GO/internal/pkg/upload"
	HGUtils "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"errors"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	hgLegacyImageName = regexp.MustCompile(`^(?:[0-9]{23}_[0-9]{6}_[0-9a-f]{16}|[0-9]{14}_[0-9]{3,20})\.(?:jpe?g|png|webp)$`) // 只接受旧上传器生成的商城图片名。
)

var hgLegacyImageOrigin = errors.New("旧商城图片原存储无法确认") // 不能根据文件名推测原对象位置。

type hgLegacyImageSource struct {
	dir    string // 服务端上传使用的固定模块目录。
	lock   string // 预约时按 id、安全状态和上传者锁行。
	remove string // 到期后按权威行和对象定位移除登记，不修改关联业务。
}

type hgLegacyImageStore struct {
	origin string          // 业务上传器用于生成原始 URL 的固定前缀；必须与数据库记录一致。
	remote *HGSeaweedStore // 独立 S3 清理身份；nil 表示受控单节点本地文件。
	scope  string          // 绑定原存储位置的摘要，配置变更后旧任务不能被错误位置领取。
}

var hgLegacyImageSources = map[string]hgLegacyImageSource{
	"legacy_mall":              {dir: "mall_product", lock: SQL.HGMediaLegacyMallImageLockSQL, remove: SQL.HGMediaLegacyMallImageRemoveSQL},
	"legacy_commerce":          {dir: "commerce_product", lock: SQL.HGMediaLegacyCommerceImageLockSQL, remove: SQL.HGMediaLegacyCommerceImageRemoveSQL},
	"legacy_commerce_category": {dir: "commerce_category", lock: SQL.HGMediaLegacyCategoryImageLockSQL, remove: SQL.HGMediaLegacyCategoryImageRemoveSQL},
}

// hgConfigureLegacyImageCleanup 使用原商城的存储定位；未显式授权环境、桶或目录时不具备清理能力。
func hgConfigureLegacyImageCleanup() (*hgLegacyImageStore, error) {
	hgLocal := os.Getenv("MLC_MEDIA_LEGACY_LOCAL_IMAGE_CLEANUP") == "true"
	hgRemote := os.Getenv("MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP") == "true"
	if os.Getenv("SERVER_ENV") != "debug" || !hgLocal && !hgRemote {
		return nil, nil
	}
	hgCfg, hgErr := HGConfig.GetVideoCommentConfig() // 与两个商城模块使用相同的上传存储配置。
	if hgErr != nil {
		return nil, errors.New("不能核验旧商城图片存储")
	}
	if hgCfg.Storage.Type == "local" && hgLocal {
		hgScope, hgErr := HGUpload.HGLocalUploadScope()
		if hgErr != nil {
			return nil, hgErr
		}
		return &hgLegacyImageStore{origin: HGUpload.DefaultConfig().BaseURL + "/uploads/", scope: hgScope}, nil
	}
	if hgCfg.Storage.Type != "s3" || !hgRemote {
		return nil, nil
	}
	hgKey := os.Getenv("MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP_ACCESS_KEY")
	hgSecret := os.Getenv("MLC_MEDIA_LEGACY_S3_IMAGE_CLEANUP_SECRET_KEY")
	if hgKey == "" || hgSecret == "" || hgKey == hgCfg.Storage.AccessKeyID ||
		hgKey == os.Getenv("MLC_MEDIA_CLEANUP_S3_ACCESS_KEY") || hgKey == os.Getenv("MLC_IM_S3_ACCESS_KEY") ||
		hgBucketConflicts(hgCfg.Storage.Bucket) {
		return nil, errors.New("旧商城图片 S3 清理需要独立桶和清理身份")
	}
	hgStore, hgErr := HGNewSeaweedStore(hgCfg.Storage.Endpoint, hgCfg.Storage.Region, hgCfg.Storage.Bucket, hgKey, hgSecret)
	if hgErr != nil {
		return nil, hgErr
	}
	hgOrigin := strings.TrimRight(strings.TrimSpace(hgCfg.Storage.CDNBaseURL), "/") + "/"
	return &hgLegacyImageStore{origin: hgOrigin, remote: hgStore, scope: hgStore.hgRemovalScope("legacy-shop", hgOrigin)}, nil
}

// hgBucketConflicts 防止把持有公开商城文件的清理身份指向新媒体或私有聊天桶。
func hgBucketConflicts(hgBucket string) bool {
	return hgBucket == "" || hgBucket == os.Getenv("MLC_MEDIA_S3_BUCKET") || hgBucket == os.Getenv("MLC_IM_S3_BUCKET")
}

// hgLegacyImageID 验证仅允许三张旧商城图表及其规范的正数主键。
func hgLegacyImageID(hgSource, hgRawID string) (hgLegacyImageSource, uint64, error) {
	hgSpec, hgKnown := hgLegacyImageSources[hgSource]
	hgID, hgErr := strconv.ParseUint(hgRawID, 10, 64)
	if !hgKnown || hgErr != nil || hgID == 0 || strconv.FormatUint(hgID, 10) != hgRawID {
		return hgSpec, 0, HGErrInvalid
	}
	return hgSpec, hgID, nil
}

// hgLockLegacyImage 只读锁定本人已结束上传的记录；行状态不变，原存储必须能确定。
func (s *HGService) hgLockLegacyImage(hgCtx context.Context, hgTx *sql.Tx, hgSpec hgLegacyImageSource, hgID uint64, hgActor string) (string, error) {
	var hgURL, hgKey string // 仅从权威行读取，用于比对本地存储，不返回或记录。
	if hgErr := hgTx.QueryRowContext(hgCtx, hgSpec.lock, hgID, hgActor).Scan(&hgURL, &hgKey); hgErr != nil {
		if errors.Is(hgErr, sql.ErrNoRows) {
			return "", HGErrConflict
		}
		return "", hgErr
	}
	if _, hgValid := hgLegacyImageFileName(hgSpec.dir, hgKey); !hgValid || hgURL != s.hgLegacyImages.origin+hgKey {
		return "", hgLegacyImageOrigin // 不能确认是原存储时，既不删文件也不锁住资源。
	}
	return hgKey, nil
}

// hgLegacyImageFileName 验证对象键的目录和文件名均属于同一上传用途，返回不含目录的文件名。
func hgLegacyImageFileName(hgDir, hgKey string) (string, bool) {
	hgSuffix, hgLocal := strings.CutPrefix(hgKey, hgDir+"/hg_"+hgDir+"_")
	if hgLocal && hgLegacyImageName.MatchString(hgSuffix) {
		return "hg_" + hgDir + "_" + hgSuffix, true
	}
	var hgValid bool
	switch hgDir {
	case "mall_product":
		hgValid = HGMediaKey.HGImageKeyValid("product_main", hgKey)
	case "commerce_product":
		hgValid = HGMediaKey.HGImageKeyValid("product_main", hgKey) ||
			HGMediaKey.HGImageKeyValid("product_detail", hgKey) || HGMediaKey.HGImageKeyValid("product_sku", hgKey)
	case "commerce_category":
		hgValid = HGMediaKey.HGImageKeyValid("product_category", hgKey)
	}
	if hgValid {
		hgName := path.Base(hgKey)
		switch path.Ext(hgName) {
		case ".jpg", ".png", ".webp":
			return hgName, true
		}
	}
	return "", false
}

// hgRemoveLegacyLocalImage 只在已核对来源目录内移除普通文件；缺少可信目录不能视为文件已删。
func hgRemoveLegacyLocalImage(hgRootDir, hgDir, hgKey string) error {
	_, hgValid := hgLegacyImageFileName(hgDir, hgKey)
	if !hgValid {
		return HGErrInvalid
	}
	return HGUpload.HGRemoveLocalUploadObject(hgRootDir, hgKey)
}

func hgAuditLegacyCleanup(hgCtx context.Context, hgTx *sql.Tx, hgActor, hgSource, hgID, hgAction string) error {
	hgRequest := HGUtils.From(hgCtx) // 沿用现有请求追踪号，仅审计来源和记录 ID。
	if hgRequest == "" || len(hgRequest) > 64 {
		hgRequest = HGUtils.GenerateTID()
	}
	_, hgErr := hgTx.ExecContext(hgCtx, SQL.HGInsertIAMAudit, hgActor, hgAction, hgSource, hgID, hgRequest, `{}`)
	return hgErr
}
