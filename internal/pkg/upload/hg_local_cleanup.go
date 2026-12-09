package HGUploadPackage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// HGAvatarUploadDir 是当前头像上传器的固定本地目录，不从资料或请求提取。
const HGAvatarUploadDir = "user"

var hgAvatarName = regexp.MustCompile(`^hg_user_(?:[0-9]{23}_[0-9]{6}_[0-9a-f]{16}|[0-9]{14}_[0-9]{3,20})\.(?:jpe?g|png|gif|webp)$`)

// HGAvatarFileNameValid 只判断服务端生成的文件名格式，不能用作头像归属证明。
func HGAvatarFileNameValid(hgName string) bool {
	return hgAvatarName.MatchString(hgName)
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
	hgRootInfo, hgErr := os.Lstat(hgRootDir)
	if hgErr != nil || !hgRootInfo.IsDir() {
		return errors.New("本地上传根目录不可确认")
	}
	hgRoot, hgErr := os.OpenRoot(hgRootDir)
	if hgErr != nil {
		return hgErr
	}
	defer hgRoot.Close()
	hgOpenedRoot, hgErr := hgRoot.Stat(".")
	if hgErr != nil || !os.SameFile(hgRootInfo, hgOpenedRoot) {
		return errors.New("本地上传根目录已变动")
	}
	hgDirInfo, hgErr := hgRoot.Lstat(hgDir)
	if hgErr != nil || !hgDirInfo.IsDir() {
		return errors.New("本地上传子目录不可确认")
	}
	hgParent, hgErr := hgRoot.OpenRoot(hgDir)
	if hgErr != nil {
		return hgErr
	}
	defer hgParent.Close()
	hgOpenedDir, hgErr := hgParent.Stat(".")
	if hgErr != nil || !os.SameFile(hgDirInfo, hgOpenedDir) {
		return errors.New("本地上传子目录已变动")
	}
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
