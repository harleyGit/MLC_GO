package HGUploadPackage

import (
	"MLC_GO/internal/pkg/media"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// HGAvatarUploadDir 是历史头像目录和兼容的上传模块名。
const HGAvatarUploadDir = "user"

var hgAvatarName = regexp.MustCompile(`^hg_user_(?:[0-9]{23}_[0-9]{6}_[0-9a-f]{16}|[0-9]{14}_[0-9]{3,20})\.(?:jpe?g|png|gif|webp)$`)

// HGAvatarFileNameValid 只判断服务端生成的文件名格式，不能用作头像归属证明。
func HGAvatarFileNameValid(hgName string) bool {
	return path.Base(hgName) == hgName && HGAvatarObjectKey(hgName) != ""
}

// HGAvatarObjectKey 解析上传归属的文件定位。旧登记存文件名，新登记直接存对象键。
func HGAvatarObjectKey(hgRef string) string {
	if path.Base(hgRef) != hgRef {
		if HGAvatarObjectKeyValid(hgRef) {
			return hgRef
		}
		return ""
	}
	if hgAvatarName.MatchString(hgRef) {
		return HGAvatarUploadDir + "/" + hgRef
	}
	if hgShortAvatarExtensionAllowed(hgRef) {
		return media.HGMonthlyImageKeyFromFileName("user_avatar", hgRef)
	}
	return ""
}

// HGAvatarObjectKeyValid 检查指定键是否为受控的本地头像路径，包括两种历史格式。
func HGAvatarObjectKeyValid(hgKey string) bool {
	hgName := path.Base(hgKey)
	if hgAvatarName.MatchString(hgName) {
		return hgKey == HGAvatarUploadDir+"/"+hgName
	}
	return hgShortAvatarExtensionAllowed(hgName) && media.HGImageKeyValid("user_avatar", hgKey)
}

func hgShortAvatarExtensionAllowed(hgName string) bool {
	switch path.Ext(hgName) {
	case ".jpg", ".png", ".gif", ".webp":
		return true
	default:
		return false
	}
}

// HGLocalUploadScope 区分不同主机和绝对上传目录；不让其他本地卷把文件缺失视作回收完成。
func HGLocalUploadScope() (string, error) {
	hgHost, hgErr := os.Hostname()
	if hgErr != nil {
		return "", hgErr
	}
	hgPath, hgErr := filepath.Abs(DefaultUploadDir)
	if hgErr != nil {
		return "", hgErr
	}
	hgDigest := sha256.Sum256([]byte("local-upload\x00" + hgHost + "\x00" + hgPath))
	return hex.EncodeToString(hgDigest[:]), nil
}

// HGRemoveLocalUploadFile 只在核验的目录描述符内移除普通文件。调用者还须校验用途和原件归属。
func HGRemoveLocalUploadFile(hgRootDir, hgDir, hgName string) error {
	for _, hgPart := range []string{hgDir, hgName} {
		if hgPart == "" || hgPart == "." || hgPart == ".." || strings.ContainsAny(hgPart, `/\`) {
			return errors.New("本地上传文件定位无效")
		}
	}
	return HGRemoveLocalUploadObject(hgRootDir, hgDir+"/"+hgName)
}

// HGOpenLocalUploadParent 打开相对对象键的父目录，拒绝穿越或目录符号链接。
// 调用方须事先校验用途和资源归属、检查文件状态，并关闭返回的目录描述符。
func HGOpenLocalUploadParent(hgRootDir, hgKey string) (*os.Root, string, error) {
	hgParts := strings.Split(hgKey, "/")
	if len(hgParts) < 2 {
		return nil, "", errors.New("本地上传文件定位无效")
	}
	for _, hgPart := range hgParts {
		if hgPart == "" || hgPart == "." || hgPart == ".." || strings.Contains(hgPart, `\`) {
			return nil, "", errors.New("本地上传文件定位无效")
		}
	}
	hgRootInfo, hgErr := os.Lstat(hgRootDir)
	if hgErr != nil {
		return nil, "", hgErr
	}
	if !hgRootInfo.IsDir() {
		return nil, "", errors.New("本地上传根目录不可确认")
	}
	hgRoot, hgErr := os.OpenRoot(hgRootDir)
	if hgErr != nil {
		return nil, "", hgErr
	}
	hgOpenedRoot, hgErr := hgRoot.Stat(".")
	if hgErr != nil || !os.SameFile(hgRootInfo, hgOpenedRoot) {
		hgRoot.Close()
		return nil, "", errors.New("本地上传根目录已变动")
	}
	for _, hgPart := range hgParts[:len(hgParts)-1] {
		hgChild, hgOpenErr := hgOpenUploadSubdir(hgRoot, hgPart)
		hgRoot.Close()
		if hgOpenErr != nil {
			return nil, "", hgOpenErr
		}
		hgRoot = hgChild
	}
	return hgRoot, hgParts[len(hgParts)-1], nil
}

func hgOpenUploadSubdir(hgRoot *os.Root, hgDir string) (*os.Root, error) {
	hgDirInfo, hgErr := hgRoot.Lstat(hgDir)
	if hgErr != nil {
		return nil, hgErr
	}
	if !hgDirInfo.IsDir() {
		return nil, errors.New("本地上传子目录不可确认")
	}
	hgParent, hgErr := hgRoot.OpenRoot(hgDir)
	if hgErr != nil {
		return nil, hgErr
	}
	hgOpenedDir, hgErr := hgParent.Stat(".")
	if hgErr != nil || !os.SameFile(hgDirInfo, hgOpenedDir) {
		hgParent.Close()
		return nil, errors.New("本地上传子目录已变动")
	}
	return hgParent, nil
}

// HGRemoveLocalUploadObject 从核验后的分片或历史目录移除普通文件。调用方仍须校验用途和原件归属。
func HGRemoveLocalUploadObject(hgRootDir, hgKey string) error {
	hgParent, hgName, hgErr := HGOpenLocalUploadParent(hgRootDir, hgKey)
	if hgErr != nil {
		return hgErr
	}
	defer hgParent.Close()
	hgInfo, hgErr := hgParent.Lstat(hgName)
	if errors.Is(hgErr, os.ErrNotExist) {
		return nil // 仅确认到原所属目录时，文件不存在才可按幂等成功处理。
	}
	if hgErr != nil || !hgInfo.Mode().IsRegular() {
		return errors.New("本地上传原文件不是可确认的普通文件")
	}
	if hgErr = hgParent.Remove(hgName); hgErr != nil && !errors.Is(hgErr, os.ErrNotExist) {
		return hgErr
	}
	if _, hgErr = hgParent.Lstat(hgName); !errors.Is(hgErr, os.ErrNotExist) {
		return errors.New("未确认本地上传文件已删除")
	}
	return nil
}
