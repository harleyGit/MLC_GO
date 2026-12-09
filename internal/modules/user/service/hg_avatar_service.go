package UserServicePackage

import (
	"MLC_GO/internal/pkg/logHG"
	HGUploadPackage "MLC_GO/internal/pkg/upload"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
)

// region 错误定义

var (
	ErrAvatarUploadFailed = errors.New("头像上传失败")
	ErrAvatarNotFound     = errors.New("头像不存在")
)

// endregion

// region 响应结构

// AvatarUploadResult 头像上传结果。
type AvatarUploadResult struct {
	AvatarURL string `json:"avatarUrl"` // 头像访问 URL
	FileName  string `json:"fileName"`  // 文件名
	IsNew     bool   `json:"isNew"`     // 是否新上传
}

// endregion

// region 头像服务

// AvatarService 保存站内头像；跨进程并发替换由数据库行锁串行提交，不在写文件时持锁。
type AvatarService struct {
	userSvc  *UserService              // 用户资料、归属事务和资料列表缓存。
	uploader *HGUploadPackage.Uploader // 默认本地头像上传器，只写固定 user 目录。
}

// NewAvatarService 创建头像服务。
func NewAvatarService(userSvc *UserService) *AvatarService {
	return &AvatarService{
		userSvc:  userSvc,
		uploader: HGUploadPackage.NewDefaultUploader(),
	}
}

// endregion

// region 业务方法

// UploadAvatarFromBytes 先保存新头像文件，成功后才替换当前资料的引用。
func (s *AvatarService) UploadAvatarFromBytes(ctx context.Context, userID string, imageData []byte, ext string) (*AvatarUploadResult, error) {
	return s.uploadAvatar(ctx, userID, func() (*HGUploadPackage.UploadResult, error) {
		return s.uploader.UploadFromBytes(imageData, HGUploadPackage.HGAvatarUploadDir, ext)
	})
}

// UploadAvatarFromReader 从流上传用户头像，避免高并发下整文件常驻内存。
func (s *AvatarService) UploadAvatarFromReader(ctx context.Context, userID string, reader io.Reader, size int64, ext string) (*AvatarUploadResult, error) {
	return s.uploadAvatar(ctx, userID, func() (*HGUploadPackage.UploadResult, error) {
		return s.uploader.UploadFromReader(reader, size, HGUploadPackage.HGAvatarUploadDir, ext)
	})
}

// uploadAvatar 先保存新文件，再原子切换资料并登记可确认的旧原件回收；外链或未登记原件不碰。
func (s *AvatarService) uploadAvatar(ctx context.Context, userID string, upload func() (*HGUploadPackage.UploadResult, error)) (*AvatarUploadResult, error) {
	if _, err := s.userSvc.GetUserByID(ctx, userID); err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}
	hgScope, err := HGUploadPackage.HGLocalUploadScope()
	if err != nil {
		return nil, ErrAvatarUploadFailed
	}

	// 用户显式选择并保存新图时，旧文件存在也不能提前返回旧头像。
	result, err := upload()
	if err != nil {
		logHG.ErrFInfo("上传头像文件失败")
		return nil, ErrAvatarUploadFailed
	}

	hgDiscardNew, err := s.userSvc.repo.HGSaveUploadedAvatar(ctx, userID, result.FileURL, result.FileName, hgScope)
	if err != nil {
		if hgDiscardNew {
			if hgErr := HGUploadPackage.HGRemoveLocalUploadFile(HGUploadPackage.DefaultUploadDir, HGUploadPackage.HGAvatarUploadDir, result.FileName); hgErr != nil {
				logHG.ErrFInfo("未提交的新头像文件回收失败")
			}
		}
		return nil, fmt.Errorf("更新头像URL失败: %w", err)
	}
	s.userSvc.clearUserListCache(ctx)

	return &AvatarUploadResult{
		AvatarURL: result.FileURL,
		FileName:  result.FileName,
		IsNew:     true,
	}, nil
}

// UploadAvatar 从 multipart 文件上传用户头像（兼容旧方式）。
func (s *AvatarService) UploadAvatar(ctx context.Context, userID string, fileHeader *multipart.FileHeader) (*AvatarUploadResult, error) {
	if fileHeader == nil {
		return nil, fmt.Errorf("文件为空")
	}

	// 打开文件流，避免 multipart 上传时整文件读入内存。
	src, err := fileHeader.Open()
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %w", err)
	}
	defer src.Close()

	// 获取文件扩展名
	ext := HGUploadPackage.GetFileExt(fileHeader.Filename)

	return s.UploadAvatarFromReader(ctx, userID, src, fileHeader.Size, ext)
}

// GetAvatarURL 获取用户头像 URL。
func (s *AvatarService) GetAvatarURL(ctx context.Context, userID string) (string, error) {
	userDTO, err := s.userSvc.GetUserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if userDTO.AvatarURL == nil {
		return "", nil
	}
	return *userDTO.AvatarURL, nil
}

// endregion
