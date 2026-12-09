package media

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

var hgLegacyS3Unconfirmed = errors.New("S3 未确认旧资源对象已删除") // 不向客户端返回桶、对象键或存储错误细节。

// hgPurgeOriginals 仅接收已由来源、归属和服务端命名校验的单资源对象键。
// 不在事务中调用；版本化桶、缺探测权限和未知响应都不能视为原文件删除。
func (s *HGSeaweedStore) hgPurgeOriginals(hgCtx context.Context, hgKeys []string) error {
	if s == nil || len(hgKeys) == 0 || len(hgKeys) > 2 {
		return HGErrInvalid
	}
	hgBucket := aws.String(s.bucket) // 来自对应业务配置，不接受覆盖。
	hgVersioning, hgErr := s.client.GetBucketVersioning(hgCtx, &s3.GetBucketVersioningInput{Bucket: hgBucket})
	if hgErr != nil || hgVersioning.Status != "" {
		return hgLegacyS3Unconfirmed
	}
	for _, hgKey := range hgKeys {
		if _, hgErr = s.client.DeleteObject(hgCtx, &s3.DeleteObjectInput{Bucket: hgBucket, Key: aws.String(hgKey)}); hgErr != nil {
			return hgLegacyS3Unconfirmed
		}
		_, hgErr = s.client.HeadObject(hgCtx, &s3.HeadObjectInput{Bucket: hgBucket, Key: aws.String(hgKey)})
		var hgMissing *s3types.NotFound
		if !errors.As(hgErr, &hgMissing) {
			return hgLegacyS3Unconfirmed // 必须明确不存在；不能把 403、连接错误或仍存在误报为成功。
		}
	}
	return nil
}
