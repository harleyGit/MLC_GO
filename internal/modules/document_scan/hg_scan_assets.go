package documentscan

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var hgScanBucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// HGScanS3Identity 是扫描专用 S3 凭据，只能从受信配置获得，禁止记录或序列化。
type HGScanS3Identity struct {
	AccessKey string // 具有单一动作权限的服务账号标识。
	SecretKey string // 与 AccessKey 对应的签名秘密。
}

// HGScanS3Config 是 SeaweedFS 的内部私有存储配置，不能从 HTTP 请求构造。
type HGScanS3Config struct {
	Endpoint string           // 独立私有 S3 网关的 HTTPS 根地址，不含路径、凭据或查询。
	CAFile   string           // 私有网关的可选 PEM 信任根；为空时使用系统信任根。
	Region   string           // 对象存储签名区域。
	Bucket   string           // 扫描专用私有桶，部署前须验证匿名拒绝及生命周期策略。
	Write    HGScanS3Identity // 只能 PUT 扫描前缀，不授予读、删、列举权限。
	Read     HGScanS3Identity // 只读指定前缀，不授予写、删、列举权限。
	Delete   HGScanS3Identity // 只删指定前缀，不授予写、读、列举权限。
}

type hgSeaweedScanAssets struct {
	bucket string     // 可信配置固定的私有桶。
	write  *s3.Client // 只提交新私有对象。
	read   *s3.Client // 只读取经服务端验证归属的对象。
	remove *s3.Client // 回收经过持久队列验证的对象。
}

// HGNewSeaweedScanAssets 复用项目 AWS SDK，为扫描源件与结果提供独立私有存储。
// 只构造客户端；调用方须先验证网关的条件写、对象校验、访问策略及回收语义。
func HGNewSeaweedScanAssets(config HGScanS3Config) (HGScanAssets, error) {
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		(endpoint.Path != "/" && endpoint.Path != "") || !hgScanBucketName.MatchString(config.Bucket) || config.Region == "" {
		return nil, errors.New("扫描私有 SeaweedFS 地址或桶不合法")
	}
	seen := make(map[string]bool, 3)
	for _, identity := range []HGScanS3Identity{config.Write, config.Read, config.Delete} {
		if identity.AccessKey == "" || identity.SecretKey == "" || seen[identity.AccessKey] {
			return nil, errors.New("扫描私有存储的写入、读取和清理须使用三个独立身份")
		}
		seen[identity.AccessKey] = true
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if config.CAFile != "" {
		pem, err := os.ReadFile(config.CAFile)
		if err != nil {
			return nil, errors.New("扫描 S3 的受信 CA 文件不可读")
		}
		pool, err := x509.SystemCertPool()
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("扫描 S3 的受信 CA 文件无有效证书")
		}
		tlsConfig.RootCAs = pool
	}
	client := &http.Client{
		Transport: &http.Transport{MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8, IdleConnTimeout: 60 * time.Second,
			TLSClientConfig: tlsConfig, TLSHandshakeTimeout: 4 * time.Second, ResponseHeaderTimeout: 12 * time.Second},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	newClient := func(identity HGScanS3Identity) *s3.Client {
		return s3.NewFromConfig(aws.Config{
			Region: config.Region, Credentials: credentials.NewStaticCredentialsProvider(identity.AccessKey, identity.SecretKey, ""),
			HTTPClient: client, RetryMaxAttempts: 2,
		}, func(options *s3.Options) {
			options.BaseEndpoint = aws.String(strings.TrimRight(config.Endpoint, "/"))
			options.UsePathStyle = true
		})
	}
	return &hgSeaweedScanAssets{bucket: config.Bucket, write: newClient(config.Write), read: newClient(config.Read),
		remove: newClient(config.Delete)}, nil
}

// hgScanObjectKey 不接受用户文件名、URL 或客户端路径。
func hgScanObjectKey(purpose, assetID string) (string, error) {
	id, ok := hgScanUUID(assetID)
	if !ok || (purpose != hgScanSourcePurpose && purpose != hgScanResultPurpose) {
		return "", errors.New("扫描资产标识不合法")
	}
	return purpose + "/" + id, nil
}

func (s *hgSeaweedScanAssets) HGPutPrivateScanAsset(ctx context.Context, meta HGScanAssetMeta, content io.ReadSeeker) error {
	key, err := hgScanObjectKey(meta.Purpose, meta.AssetID)
	if err != nil {
		return err
	}
	if content == nil || meta.Bytes < 1 || meta.Bytes > hgMaxScanResultBytes || meta.MIME == "" {
		return errors.New("私有扫描对象元数据不合法")
	}
	size, err := content.Seek(0, io.SeekEnd)
	if err != nil || size != meta.Bytes {
		return errors.New("私有扫描对象长度与预登记不符")
	}
	if _, err := content.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = s.write.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key), Body: content,
		ContentLength: aws.Int64(meta.Bytes), ContentType: aws.String(meta.MIME),
		CacheControl: aws.String("private, no-store"), IfNoneMatch: aws.String("*"),
		ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(meta.SHA256[:])),
		Metadata:       map[string]string{"sha256": hex.EncodeToString(meta.SHA256[:])},
	})
	return err
}

func (s *hgSeaweedScanAssets) HGOpenPrivateScanAsset(ctx context.Context, meta HGScanAssetMeta) (io.ReadCloser, error) {
	key, err := hgScanObjectKey(meta.Purpose, meta.AssetID)
	if err != nil {
		return nil, err
	}
	out, err := s.read.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, err
	}
	if aws.ToInt64(out.ContentLength) != meta.Bytes || aws.ToString(out.ContentType) != meta.MIME ||
		out.Metadata["sha256"] != hex.EncodeToString(meta.SHA256[:]) {
		_ = out.Body.Close()
		return nil, errors.New("私有扫描对象头与权威记录不一致")
	}
	return out.Body, nil
}

func (s *hgSeaweedScanAssets) HGDeletePrivateScanAsset(ctx context.Context, purpose, assetID string) error {
	key, err := hgScanObjectKey(purpose, assetID)
	if err != nil {
		return err
	}
	_, err = s.remove.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	return err
}
