package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGUpload "MLC_GO/internal/pkg/upload"
	HGResponse "MLC_GO/internal/response"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const hgLegacyAvatarDir = "user" // 头像上传器使用的固定目录，不接受客户端指定存储位置。

// 只识别站内上传器使用的两代头像文件名；外链、自定义路径和查询串均不可打开。
var hgLegacyAvatarNamePattern = regexp.MustCompile(`^hg_user_([0-9]{23}_[0-9]{6}_[0-9a-f]{16}|[0-9]{14}_[0-9]{3,20})\.(jpe?g|png|gif|webp)$`)

// hgLegacyAvatarFileName 同时用于盘点和预览，解析本地引用但不读取外链或返回完整 URL。
func hgLegacyAvatarFileName(hgAvatarURL string) string {
	hgLocalPath := strings.TrimPrefix(hgAvatarURL, HGUpload.DefaultConfig().BaseURL)
	hgName, hgLocal := strings.CutPrefix(hgLocalPath, "/uploads/"+hgLegacyAvatarDir+"/")
	if !hgLocal || !hgLegacyAvatarNamePattern.MatchString(hgName) {
		return ""
	}
	return hgName
}

// hgAdminAvatarPreview 通过已鉴权的预览请求返回单张头像字节，不签发或暴露对象 URL。
func (h *HGHandler) hgAdminAvatarPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, hgOK := h.hgUser(w, r); !hgOK {
		return
	}
	hgQuery, hgErr := url.ParseQuery(r.URL.RawQuery)
	hgRawID := hgQuery.Get("avatar_id")
	hgID, hgIDErr := strconv.ParseUint(hgRawID, 10, 64)
	if hgErr != nil || len(hgQuery) != 1 || len(hgQuery["avatar_id"]) != 1 ||
		hgIDErr != nil || hgID == 0 || strconv.FormatUint(hgID, 10) != hgRawID {
		hgFail(w, r, HGErrInvalid)
		return
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer hgCancel()
	var hgAvatarURL string
	hgErr = h.service.db.QueryRowContext(hgCtx, SQL.HGMediaAdminAvatarRefSQL, hgID).Scan(&hgAvatarURL)
	if errors.Is(hgErr, sql.ErrNoRows) {
		HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.FileNotFound)
		return
	}
	if hgErr != nil {
		hgFail(w, r, hgErr)
		return
	}
	hgFile, hgMIME, hgSize, hgErr := hgOpenLegacyAvatar(HGUpload.DefaultUploadDir, hgLegacyAvatarFileName(hgAvatarURL))
	if errors.Is(hgErr, HGErrNotFound) || errors.Is(hgErr, os.ErrNotExist) {
		HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.FileNotFound)
		return
	}
	if hgErr != nil {
		HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.ServiceUnavailable)
		return
	}
	defer hgFile.Close()
	w.Header().Set("Content-Type", hgMIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(hgFile, 0, hgSize))
}

// hgOpenLegacyAvatar 只读打开上传目录内的普通图片；用同一文件描述符验证并返回有界内容。
func hgOpenLegacyAvatar(hgUploadsDir, hgName string) (*os.File, string, int64, error) {
	if !hgLegacyAvatarNamePattern.MatchString(hgName) {
		return nil, "", 0, HGErrNotFound
	}
	hgRoot, hgErr := os.OpenRoot(hgUploadsDir)
	if hgErr != nil {
		return nil, "", 0, hgErr
	}
	defer hgRoot.Close()
	hgDirInfo, hgErr := hgRoot.Lstat(hgLegacyAvatarDir)
	if hgErr != nil {
		return nil, "", 0, hgErr
	}
	if !hgDirInfo.IsDir() {
		return nil, "", 0, HGErrNotFound
	}
	hgRel := filepath.Join(hgLegacyAvatarDir, hgName)
	hgInfo, hgErr := hgRoot.Lstat(hgRel)
	if hgErr != nil {
		return nil, "", 0, hgErr
	}
	if !hgInfo.Mode().IsRegular() {
		return nil, "", 0, HGErrNotFound
	}
	hgFile, hgErr := hgRoot.Open(hgRel)
	if hgErr != nil {
		return nil, "", 0, hgErr
	}
	hgMIME, hgSize, hgErr := hgCheckLegacyAvatar(hgFile, hgInfo)
	if hgErr != nil {
		_ = hgFile.Close()
		return nil, "", 0, hgErr
	}
	return hgFile, hgMIME, hgSize, nil
}

// hgCheckLegacyAvatar 核对实际打开的文件、字节上限和头像 MIME，不整文件读入内存。
func hgCheckLegacyAvatar(hgFile *os.File, hgBefore os.FileInfo) (string, int64, error) {
	hgInfo, hgErr := hgFile.Stat()
	if hgErr != nil {
		return "", 0, hgErr
	}
	hgSize := hgInfo.Size()
	if !hgInfo.Mode().IsRegular() || !os.SameFile(hgBefore, hgInfo) || hgSize <= 0 || hgSize > HGUpload.DefaultMaxFileSize {
		return "", 0, HGErrNotFound
	}
	var hgHeader [512]byte // http.DetectContentType 的最大识别长度。
	hgN, hgErr := hgFile.ReadAt(hgHeader[:], 0)
	if hgErr != nil && !errors.Is(hgErr, io.EOF) {
		return "", 0, hgErr
	}
	hgMIME := http.DetectContentType(hgHeader[:hgN])
	switch hgMIME {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return hgMIME, hgSize, nil
	default:
		return "", 0, HGErrNotFound
	}
}
