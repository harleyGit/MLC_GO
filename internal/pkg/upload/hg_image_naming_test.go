package HGUploadPackage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/pkg/media"
)

func TestHGLocalShortImageUpload(t *testing.T) {
	hgConfig := DefaultConfig()
	hgConfig.UploadDir = t.TempDir()
	hgUploader := NewUploader(hgConfig)
	var hgJPEG bytes.Buffer
	if hgErr := jpeg.Encode(&hgJPEG, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); hgErr != nil {
		t.Fatal(hgErr)
	}
	hgImage, hgErr := hgUploader.UploadFromBytes(hgJPEG.Bytes(), HGAvatarUploadDir, "JPEG")
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	if HGAvatarObjectKey(hgImage.FilePath) != hgImage.FilePath || !media.HGImageKeyValid("user_avatar", hgImage.FilePath) ||
		strings.Count(hgImage.FilePath, "/") != 2 ||
		hgImage.FileURL != hgConfig.BaseURL+"/uploads/"+hgImage.FilePath || !strings.HasSuffix(hgImage.FileName, ".jpg") {
		t.Fatalf("头像短名或 URL 不合法：%+v", hgImage)
	}
	if HGAvatarObjectKey("0.jpg") != "ua/202601/21/0.jpg" || !HGAvatarObjectKeyValid("ua/21/0.jpg") ||
		HGAvatarObjectKeyValid("ua/22/0.jpg") || HGAvatarObjectKeyValid("ua/202602/21/0.jpg") {
		t.Fatal("头像归属的历史文件名或新对象键无法安全解析")
	}
	hgData, hgErr := os.ReadFile(filepath.Join(hgConfig.UploadDir, hgImage.FilePath))
	if hgErr != nil || !bytes.Equal(hgData, hgJPEG.Bytes()) {
		t.Fatalf("无法按新路径读取原图：%v", hgErr)
	}

	hgErr = hgUploader.UploadFromReaderToKeyContext(context.Background(), bytes.NewReader(hgJPEG.Bytes()), int64(hgJPEG.Len()), hgImage.FilePath, "jpg")
	if !errors.Is(hgErr, HGErrUploadObjectExists) {
		t.Fatalf("同键上传应拒绝覆盖：%v", hgErr)
	}
	if _, hgErr = os.Stat(filepath.Join(hgConfig.UploadDir, hgImage.FilePath)); hgErr != nil {
		t.Fatalf("失败的同键上传影响了原图：%v", hgErr)
	}
	if hgErr = HGRemoveLocalUploadObject(hgConfig.UploadDir, hgImage.FilePath); hgErr != nil {
		t.Fatal(hgErr)
	}
	if _, hgErr = os.Stat(filepath.Join(hgConfig.UploadDir, hgImage.FilePath)); !errors.Is(hgErr, os.ErrNotExist) {
		t.Fatalf("未删除已核验原图：%v", hgErr)
	}
}

func TestHGS3ImageConditionalRetry(t *testing.T) {
	hgRequests := make(chan *http.Request, 2)
	hgServer := httptest.NewServer(http.HandlerFunc(func(hgW http.ResponseWriter, hgR *http.Request) {
		hgRequests <- hgR
		if len(hgRequests) == 1 {
			hgW.WriteHeader(http.StatusOK)
			return
		}
		hgW.WriteHeader(http.StatusPreconditionFailed)
	}))
	defer hgServer.Close()

	hgConfig := DefaultConfig()
	hgConfig.StorageType = "s3"
	hgConfig.S3Config = &S3Config{
		Endpoint: hgServer.URL, Region: "test", BucketName: "images",
		AccessKeyID: "test-key", SecretAccessKey: "test-secret",
		CDNBaseURL: "https://example.test", RequestTimeout: time.Second,
	}
	hgUploader, hgErr := NewUploaderStrict(hgConfig)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	hgOriginal, hgErr := hgUploader.PrepareUploadTarget("product_sku", "jpg")
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	hgVariant, hgErr := hgUploader.HGPrepareProductVariant(hgOriginal.FilePath, 160)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	hgJPEG := []byte{0xff, 0xd8, 0xff, 0xd9}
	for _, hgExpected := range []error{nil, HGErrUploadObjectExists} {
		hgErr = hgUploader.UploadFromReaderToKeyContext(context.Background(), bytes.NewReader(hgJPEG), int64(len(hgJPEG)), hgVariant.FilePath, "jpg")
		if !errors.Is(hgErr, hgExpected) {
			t.Fatalf("预占对象键重试：%v，预期 %v", hgErr, hgExpected)
		}
	}
	for range 2 {
		hgR := <-hgRequests
		if hgR.URL.Path != "/images/"+hgVariant.FilePath || hgR.Header.Get("If-None-Match") != "*" ||
			!strings.Contains(hgR.Header.Get("Authorization"), "SignedHeaders=host;if-none-match;") ||
			!strings.Contains(hgR.Header.Get("Cache-Control"), "immutable") {
			t.Fatal("对象键、签名条件头或派生图缓存头不正确")
		}
	}
}
