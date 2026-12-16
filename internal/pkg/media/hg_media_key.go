// Package media 统一生成和校验图片存储对象键。
package media

import (
	"fmt"
	"hash/crc32"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"MLC_GO/internal/pkg/idgen"
)

const hgMediaShardCount = 256
const hgImageEpochMS = int64(1767225600000) // 2026-01-01 00:00:00 UTC，发布后不得修改。

var hgImageEpoch = time.UnixMilli(hgImageEpochMS).UTC()

var hgMediaScenes = map[string]string{
	"user_avatar": "ua", "user_cover": "uc",
	"product_main": "pm", "product_detail": "pd", "product_sku": "ps", "product_category": "pc",
	"shop_logo": "sl", "shop_cover": "sc",
	"video_cover": "vc", "video_snapshot": "vs",
	"chat_image": "ci", "comment_image": "cm", "notification_image": "ni",
	"operation_image": "oi", "feedback_image": "fi",
}

var hgMediaExtensions = map[string]string{
	"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "image/gif": "gif", "image/avif": "avif",
}

// HGMediaKey 是由服务端分配的原图定位信息，存储驱动自行决定桶与访问域名。
type HGMediaKey struct {
	AssetID   string // 区分大小写的 Base62 Snowflake ID，最长 11 字符。
	FileName  string // AssetID 加上经 MIME 映射的扩展名，不含路径。
	ObjectKey string // scene/shard/FileName；分片为两位小写十六进制。
}

// HGMediaKeyGenerator 复用同一节点发号器，供多个上传入口并发使用。
type HGMediaKeyGenerator struct {
	hgNode *idgen.HGSnowflake // 进程内共享的 Snowflake 节点。
}

// HGNewMediaKeyGenerator 创建命名生成器；应在进程启动时初始化一次。
func HGNewMediaKeyGenerator(hgNodeID int64) (*HGMediaKeyGenerator, error) {
	hgNode, hgErr := idgen.NewHGSnowflake(hgImageEpoch, hgNodeID)
	if hgErr != nil {
		return nil, hgErr
	}
	return &HGMediaKeyGenerator{hgNode: hgNode}, nil
}

// Generate 使用服务端选定的用途和已允许的 MIME 生成原图键。
func (g *HGMediaKeyGenerator) Generate(hgPurpose, hgMIME string) (HGMediaKey, error) {
	hgScene, hgOK := hgMediaScenes[hgPurpose]
	if !hgOK {
		return HGMediaKey{}, fmt.Errorf("不支持的图片用途：%q", hgPurpose)
	}
	hgExt, hgOK := hgMediaExtensions[hgMIME]
	if !hgOK {
		return HGMediaKey{}, fmt.Errorf("不支持的图片 MIME：%q", hgMIME)
	}
	hgID, hgErr := g.hgNode.Generate()
	if hgErr != nil {
		return HGMediaKey{}, hgErr
	}
	hgAssetID := idgen.HGEncodeBase62(hgID)
	hgName := hgAssetID + "." + hgExt
	return HGMediaKey{AssetID: hgAssetID, FileName: hgName, ObjectKey: hgImageObjectKey(hgScene, hgAssetID, hgName)}, nil
}

// HGImageKeyFromFileName 用原图短名构造当前格式的对象键；非法名称返回空字符串。
func HGImageKeyFromFileName(hgPurpose, hgName string) string {
	return hgImageKeyFromFileName(hgPurpose, hgName, false)
}

// HGMonthlyImageKeyFromFileName 根据原图短名还原已登记的历史年月键；仅用于兼容。
func HGMonthlyImageKeyFromFileName(hgPurpose, hgName string) string {
	return hgImageKeyFromFileName(hgPurpose, hgName, true)
}

func hgImageKeyFromFileName(hgPurpose, hgName string, hgMonthly bool) string {
	hgScene, hgOK := hgMediaScenes[hgPurpose]
	if !hgOK {
		return ""
	}
	hgAssetID, hgExt, hgOK := strings.Cut(hgName, ".")
	if !hgOK {
		return ""
	}
	switch hgExt {
	case "jpg", "png", "webp", "gif", "avif":
		hgID, hgErr := idgen.HGDecodeBase62(hgAssetID)
		if hgErr == nil && hgID <= math.MaxInt64 {
			if hgMonthly {
				hgScene += "/" + idgen.HGTimeFromSnowflake(hgImageEpoch, hgID).Format("200601")
			}
			return hgImageObjectKey(hgScene, hgAssetID, hgName)
		}
	}
	return ""
}

func hgImageObjectKey(hgPrefix, hgAssetID, hgName string) string {
	hgShard := crc32.ChecksumIEEE([]byte(hgAssetID)) % hgMediaShardCount
	return fmt.Sprintf("%s/%02x/%s", hgPrefix, hgShard, hgName)
}

// HGImageKeyValid 校验当前及历史原图键，年月（如有）和分片必须与发号 ID 严格匹配。
func HGImageKeyValid(hgPurpose, hgKey string) bool {
	hgMonthly := strings.Count(hgKey, "/") == 3
	hgExpected := hgImageKeyFromFileName(hgPurpose, path.Base(hgKey), hgMonthly)
	return hgExpected != "" && hgExpected == hgKey
}

// HGProductVariantKey 基于已分配的商品原图键生成同目录、同 ID 的 JPEG 派生图键。
func HGProductVariantKey(hgOriginal string, hgWidth int) (string, error) {
	if hgWidth < 1 || hgWidth > 1280 || !hgProductImageKeyValid(hgOriginal) {
		return "", fmt.Errorf("商品派生图原图键或宽度无效")
	}
	return strings.TrimSuffix(hgOriginal, path.Ext(hgOriginal)) + "_w" + strconv.Itoa(hgWidth) + ".jpg", nil
}

// HGProductVariantKeyValid 校验当前及历史短名 JPEG 派生图键及其宽度，用于不可变缓存。
func HGProductVariantKeyValid(hgKey string) bool {
	hgStem, hgJPEG := strings.CutSuffix(hgKey, ".jpg")
	hgOriginal, hgWidth, hgVariant := strings.Cut(hgStem, "_w")
	hgPixels, hgErr := strconv.Atoi(hgWidth)
	return hgJPEG && hgVariant && hgErr == nil && hgPixels >= 1 && hgPixels <= 1280 &&
		strconv.Itoa(hgPixels) == hgWidth && hgProductImageKeyValid(hgOriginal+".jpg")
}

func hgProductImageKeyValid(hgKey string) bool {
	switch hgScene, _, _ := strings.Cut(hgKey, "/"); hgScene {
	case "pm":
		return HGImageKeyValid("product_main", hgKey)
	case "pd":
		return HGImageKeyValid("product_detail", hgKey)
	case "ps":
		return HGImageKeyValid("product_sku", hgKey)
	default:
		return false
	}
}
