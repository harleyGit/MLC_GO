package UserServicePackage

import (
	UserDtoPackage "MLC_GO/internal/modules/user/dto"
	"MLC_GO/internal/pkg/logHG"
	HGUploadPackage "MLC_GO/internal/pkg/upload"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"sync"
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

// AvatarService 头像服务，支持百万级并发。
type AvatarService struct {
	userSvc  *UserService
	uploader *HGUploadPackage.Uploader

	// 并发控制：每个用户同时只能上传一次
	userLocks sync.Map
}

// NewAvatarService 创建头像服务。
func NewAvatarService(userSvc *UserService) *AvatarService {
	return &AvatarService{
		userSvc:  userSvc,
		uploader: HGUploadPackage.NewDefaultUploader(),
	}
}

// getUserLock 获取用户级别的锁，防止同一用户并发上传。
func (s *AvatarService) getUserLock(userID string) *sync.Mutex {
	val, _ := s.userLocks.LoadOrStore(userID, &sync.Mutex{})
	return val.(*sync.Mutex)
}

// endregion

// region 业务方法

// UploadAvatarFromBytes 先保存新头像文件，成功后才替换当前资料的引用。
func (s *AvatarService) UploadAvatarFromBytes(ctx context.Context, userID string, imageData []byte, ext string) (*AvatarUploadResult, error) {
	return s.uploadAvatar(ctx, userID, func() (*HGUploadPackage.UploadResult, error) {
		return s.uploader.UploadFromBytes(imageData, "user", ext)
	})
}

// UploadAvatarFromReader 从流上传用户头像，避免高并发下整文件常驻内存。
func (s *AvatarService) UploadAvatarFromReader(ctx context.Context, userID string, reader io.Reader, size int64, ext string) (*AvatarUploadResult, error) {
	return s.uploadAvatar(ctx, userID, func() (*HGUploadPackage.UploadResult, error) {
		return s.uploader.UploadFromReader(reader, size, "user", ext)
	})
}

// uploadAvatar 先保存再切换引用。旧 URL 无归属登记，不能由替换请求推断文件已无其他引用。
func (s *AvatarService) uploadAvatar(ctx context.Context, userID string, upload func() (*HGUploadPackage.UploadResult, error)) (*AvatarUploadResult, error) {
	// 1. 获取用户锁，防止并发上传
	lock := s.getUserLock(userID)
	lock.Lock()
	defer lock.Unlock()

	// 2. 查询用户当前头像
	if _, err := s.userSvc.GetUserByID(ctx, userID); err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}

	// 用户显式选择并保存新图时，旧文件存在也不能提前返回旧头像。
	result, err := upload()
	if err != nil {
		logHG.ErrFInfo("上传头像失败: %v", err)
		return nil, ErrAvatarUploadFailed
	}

	// 新文件已写入后才修改当前资料引用，避免上传失败而丢失原头像。
	avatarURL := result.FileURL
	updateDTO := &UserDtoPackage.HGUpdateUserProfileReqDTO{
		AvatarURL: &avatarURL,
	}
	if _, err := s.userSvc.UpdateProfile(ctx, userID, updateDTO); err != nil {
		return nil, fmt.Errorf("更新头像URL失败: %w", err)
	}

	return &AvatarUploadResult{
		AvatarURL: avatarURL,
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
