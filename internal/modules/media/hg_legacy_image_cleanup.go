package media

import (
	HGConfig "MLC_GO/internal/pkg/config"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGUpload "MLC_GO/internal/pkg/upload"
	HGUtils "MLC_GO/internal/pkg/utils"
	HGResponse "MLC_GO/internal/response"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	hgLegacyImageName        = regexp.MustCompile(`^(?:[0-9]{23}_[0-9]{6}_[0-9a-f]{16}|[0-9]{14}_[0-9]{3,20})\.(?:jpe?g|png|webp)$`) // 只接受旧上传器生成的商城图片名。
	hgLegacyImageUnavailable = errors.New("旧商城图片清理不可用")                                                                              // 未启用或文件清理未确认，资产记录保留。
)

var hgLegacyImageOrigin = errors.New("旧商城图片原存储无法确认") // 不能根据文件名推测原对象位置。

type hgLegacyImageSource struct {
	dir    string // 服务端上传使用的固定模块目录。
	lock   string // 按 id、上传者和无引用条件锁行。
	claim  string // 将可绑定记录原子标为清理中。
	finish string // 原文件已确认删除后按主键和原对象键移除登记。
}

type hgLegacyImageStore struct {
	origin string          // 业务上传器用于生成原始 URL 的固定前缀；必须与数据库记录一致。
	remote *HGSeaweedStore // 独立 S3 清理身份；nil 表示受控单节点本地文件。
}

var hgLegacyImageSources = map[string]hgLegacyImageSource{
	"legacy_mall":              {dir: "mall_product", lock: SQL.HGMediaLegacyMallImageLockSQL, claim: SQL.HGMediaLegacyMallImageClaimSQL, finish: SQL.HGMediaLegacyMallImageFinishSQL},
	"legacy_commerce":          {dir: "commerce_product", lock: SQL.HGMediaLegacyCommerceImageLockSQL, claim: SQL.HGMediaLegacyCommerceImageClaimSQL, finish: SQL.HGMediaLegacyCommerceImageFinishSQL},
	"legacy_commerce_category": {dir: "commerce_category", lock: SQL.HGMediaLegacyCategoryImageLockSQL, claim: SQL.HGMediaLegacyCategoryImageClaimSQL, finish: SQL.HGMediaLegacyCategoryImageFinishSQL},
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
		return &hgLegacyImageStore{origin: HGUpload.DefaultConfig().BaseURL + "/uploads/"}, nil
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
	return &hgLegacyImageStore{origin: strings.TrimRight(strings.TrimSpace(hgCfg.Storage.CDNBaseURL), "/") + "/", remote: hgStore}, nil
}

// hgBucketConflicts 防止把持有公开商城文件的清理身份指向新媒体或私有聊天桶。
func hgBucketConflicts(hgBucket string) bool {
	return hgBucket == "" || hgBucket == os.Getenv("MLC_MEDIA_S3_BUCKET") || hgBucket == os.Getenv("MLC_IM_S3_BUCKET")
}

// hgAdminLegacyImageDelete 清理一条本人无引用旧图片；来源和数字 ID 是唯一可由客户端提交的值。
func (h *HGHandler) hgAdminLegacyImageDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	hgActor, hgOK := h.hgUser(w, r)
	if !hgOK {
		return
	}
	var hgReq struct {
		Source string `json:"source"` // 仅 M 币、人民币或类目旧图，其他来源拒绝。
		ID     string `json:"id"`     // 对应来源的正数主键字符串，不是路径或 URL。
	}
	hgDecoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)) // 单资源操作，控制请求体上限。
	hgDecoder.DisallowUnknownFields()
	if hgDecoder.Decode(&hgReq) != nil || hgDecoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer hgCancel()
	if hgErr := h.service.hgDeleteLegacyImage(hgCtx, hgActor, hgReq.Source, hgReq.ID); hgErr != nil {
		switch {
		case errors.Is(hgErr, hgLegacyImageUnavailable):
			HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.ServiceUnavailable)
		case errors.Is(hgErr, hgLegacyImageOrigin):
			HGResponse.HGFailStatus(w, r, http.StatusConflict, HGResponse.HGErrorResult{
				Code: HGResponse.InvalidParam.Code, Message: "无法确认旧图片的原始存储位置，未删除文件或记录。",
			})
		default:
			hgAdminActionFail(w, r, hgErr)
		}
		return
	}
	HGResponse.SuccessResult(w, r, map[string]string{"source": hgReq.Source, "id": hgReq.ID, "status": "deleted"})
}

// hgDeleteLegacyImage 先用原业务状态阻断新引用，再移除原文件并提交登记删除及审计。
// 文件或最终数据库提交失败时不回到可绑定状态；同一上传者可按同一 ID 重试。
func (s *HGService) hgDeleteLegacyImage(hgCtx context.Context, hgActor, hgSource, hgRawID string) error {
	hgSpec, hgKnown := hgLegacyImageSources[hgSource] // 受控来源决定题材、SQL 与物理目录。
	hgID, hgErr := strconv.ParseUint(hgRawID, 10, 64)
	if !hgKnown || hgActor == "" || hgErr != nil || hgID == 0 || strconv.FormatUint(hgID, 10) != hgRawID {
		return HGErrInvalid
	}
	if s == nil || s.hgLegacyImages == nil {
		return hgLegacyImageUnavailable
	}
	hgKey, hgErr := s.hgClaimLegacyImage(hgCtx, hgSpec, hgID, hgActor, hgSource, hgRawID)
	if hgErr != nil {
		return hgErr
	}
	if hgErr = hgCtx.Err(); hgErr != nil {
		return hgErr
	}
	if s.hgLegacyImages.remote == nil {
		hgErr = hgRemoveLegacyLocalImage(HGUpload.DefaultUploadDir, hgSpec.dir, hgKey)
	} else {
		hgErr = s.hgLegacyImages.remote.hgPurgeOriginals(hgCtx, []string{hgKey})
	}
	if hgErr != nil {
		return hgLegacyImageUnavailable
	}
	hgTx, hgErr := s.db.BeginTx(hgCtx, nil) // 短事务只删除一行并写审计，不做外部 I/O。
	if hgErr != nil {
		return hgErr
	}
	defer hgTx.Rollback()
	if hgErr = hgLegacyCleanupOne(hgTx.ExecContext(hgCtx, hgSpec.finish, hgID, hgActor, hgKey)); hgErr != nil {
		return hgErr
	}
	if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, hgSource, hgRawID, "media.legacy_image.deleted"); hgErr != nil {
		return hgErr
	}
	return hgTx.Commit()
}

// hgClaimLegacyImage 仅锁本人未提交的旧图；已删除中的行保留对部分成功后的重试能力。
func (s *HGService) hgClaimLegacyImage(hgCtx context.Context, hgSpec hgLegacyImageSource, hgID uint64, hgActor, hgSource, hgRawID string) (string, error) {
	hgTx, hgErr := s.db.BeginTx(hgCtx, nil)
	if hgErr != nil {
		return "", hgErr
	}
	defer hgTx.Rollback()
	var hgURL, hgKey string // 仅从权威行读取，用于比对本地存储，不返回或记录。
	var hgStatus int        // 1 未绑定、3 清理中；查询不准进入其他状态。
	if hgErr = hgTx.QueryRowContext(hgCtx, hgSpec.lock, hgID, hgActor).Scan(&hgURL, &hgKey, &hgStatus); hgErr != nil {
		if errors.Is(hgErr, sql.ErrNoRows) {
			return "", HGErrConflict
		}
		return "", hgErr
	}
	if _, hgValid := hgLegacyImageFileName(hgSpec.dir, hgKey); !hgValid || hgURL != s.hgLegacyImages.origin+hgKey {
		return "", hgLegacyImageOrigin // 不能确认是原存储时，既不删文件也不锁住资源。
	}
	if hgStatus == 1 {
		if hgErr = hgLegacyCleanupOne(hgTx.ExecContext(hgCtx, hgSpec.claim, hgID, hgActor)); hgErr != nil {
			return "", hgErr
		}
	}
	if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, hgSource, hgRawID, "media.legacy_image.delete_requested"); hgErr != nil {
		return "", hgErr
	}
	return hgKey, hgTx.Commit()
}

// hgLegacyImageFileName 验证对象键的目录和文件名均属于同一上传用途，返回不含目录的文件名。
func hgLegacyImageFileName(hgDir, hgKey string) (string, bool) {
	hgSuffix, hgLocal := strings.CutPrefix(hgKey, hgDir+"/hg_"+hgDir+"_")
	if !hgLocal || !hgLegacyImageName.MatchString(hgSuffix) {
		return "", false
	}
	return "hg_" + hgDir + "_" + hgSuffix, true
}

// hgRemoveLegacyLocalImage 只在已核对来源目录内移除普通文件；缺少可信目录不能视为文件已删。
func hgRemoveLegacyLocalImage(hgRootDir, hgDir, hgKey string) error {
	hgName, hgValid := hgLegacyImageFileName(hgDir, hgKey)
	if !hgValid {
		return HGErrInvalid
	}
	hgRootInfo, hgErr := os.Lstat(hgRootDir)
	if hgErr != nil || !hgRootInfo.IsDir() {
		return hgLegacyImageUnavailable
	}
	hgRoot, hgErr := os.OpenRoot(hgRootDir)
	if hgErr != nil {
		return hgErr
	}
	defer hgRoot.Close()
	hgOpenedRoot, hgErr := hgRoot.Stat(".")
	if hgErr != nil || !os.SameFile(hgRootInfo, hgOpenedRoot) {
		return hgLegacyImageUnavailable
	}
	hgInfo, hgErr := hgRoot.Lstat(hgDir)
	if hgErr != nil || !hgInfo.IsDir() {
		return hgLegacyImageUnavailable
	}
	hgParent, hgErr := hgRoot.OpenRoot(hgDir) // 将删除限定到子目录描述符，不用拼接绝对路径。
	if hgErr != nil {
		return hgErr
	}
	defer hgParent.Close()
	hgOpened, hgErr := hgParent.Stat(".")
	if hgErr != nil || !os.SameFile(hgInfo, hgOpened) {
		return hgLegacyImageUnavailable
	}
	hgInfo, hgErr = hgParent.Lstat(hgName)
	if errors.Is(hgErr, os.ErrNotExist) {
		return nil // 同一不可复用的存储键消失，允许恢复“文件已删但记录未删”的请求。
	}
	if hgErr != nil || !hgInfo.Mode().IsRegular() {
		return hgLegacyImageUnavailable
	}
	if hgErr = hgParent.Remove(hgName); hgErr != nil && !errors.Is(hgErr, os.ErrNotExist) {
		return hgErr
	}
	if _, hgErr = hgParent.Lstat(hgName); !errors.Is(hgErr, os.ErrNotExist) {
		return hgLegacyImageUnavailable
	}
	return nil
}

func hgLegacyCleanupOne(hgResult sql.Result, hgErr error) error {
	if hgErr != nil {
		return hgErr
	}
	hgN, hgErr := hgResult.RowsAffected()
	if hgErr != nil {
		return hgErr
	}
	if hgN != 1 {
		return HGErrConflict
	}
	return nil
}

func hgAuditLegacyCleanup(hgCtx context.Context, hgTx *sql.Tx, hgActor, hgSource, hgID, hgAction string) error {
	hgRequest := HGUtils.From(hgCtx) // 沿用现有请求追踪号，仅审计来源和记录 ID。
	if hgRequest == "" || len(hgRequest) > 64 {
		hgRequest = HGUtils.GenerateTID()
	}
	_, hgErr := hgTx.ExecContext(hgCtx, SQL.HGInsertIAMAudit, hgActor, hgAction, hgSource, hgID, hgRequest, `{}`)
	return hgErr
}
