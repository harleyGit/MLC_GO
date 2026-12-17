package documentscan

import (
	HGHandler "MLC_GO/internal/handler"
	HGUserJWT "MLC_GO/internal/modules/user/middleware"
	HGUserService "MLC_GO/internal/modules/user/service"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGResponse "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	hgTestInputID = "50000000-0000-4000-8000-000000000001"
	hgTestJobID   = "50000000-0000-4000-8000-000000000002"
	hgTestOwner   = "scan-test-owner"
)

// TestHGScanContract 验证页面形状、幂等快照和每页显式必填项。
func TestHGScanContract(t *testing.T) {
	base := `{"operation":"render","pipeline":"scan-v1","pages":[{"inputId":"` + hgTestInputID +
		`","sourcePage":1,"revision":3,"orientedWidth":320,"orientedHeight":480,"rotation":0,"mode":"original","strength":0,"paper":"A4"}],
"output":{"format":"pdf","ppi":300,"ocr":false}}`
	spec, err := hgDecodeScanJob([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	_, hash, refs, err := hgScanSnapshot(spec)
	if err != nil || len(refs) != 1 || refs[0] != hgTestInputID {
		t.Fatalf("未保留本人原件引用：%v, %v", refs, err)
	}
	explicit := strings.Replace(base, `"rotation":0`, `"corners":[[0,0],[1,0],[1,1],[0,1]],"rotation":0`, 1)
	same, err := hgDecodeScanJob([]byte(explicit))
	if err != nil {
		t.Fatal(err)
	}
	_, equalHash, _, _ := hgScanSnapshot(same)
	if equalHash != hash {
		t.Fatal("缺省全幅与显式全幅应具有相同的规范化快照")
	}
	for name, body := range map[string]string{
		"反向四边形": strings.Replace(explicit, "[1,0],[1,1],[0,1]", "[0,1],[1,1],[1,0]", 1),
		"缺必填字段": strings.Replace(base, `"ocr":false`, `"unrecognized":0`, 1),
		"错误强度":  strings.Replace(base, `"strength":0`, `"strength":0.5`, 1),
		"错误版本":  strings.Replace(base, "scan-v1", "scan-v999", 1),
		"尾随对象":  base + "{}",
		"跨操作字段": strings.Replace(base, `"pipeline"`, `"inputId":null,"pipeline"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hgDecodeScanJob([]byte(body)); err == nil {
				t.Fatal("非法配方不能进入队列")
			}
		})
	}
}

// TestHGScanUploadDigest 使用非个人的合成 JPEG 文件头，覆盖真实摘要、临时文件生命周期与伪装类型。
func TestHGScanUploadDigest(t *testing.T) {
	content := []byte{0xff, 0xd8, 0xff, 0x00, 0x01}
	digest := sha256.Sum256(content)
	file, input, err := hgSpoolScanInput(bytes.NewReader(content), hex.EncodeToString(digest[:]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hgCloseScanTemp(file) })
	actual, err := io.ReadAll(input.Reader)
	if err != nil || !bytes.Equal(content, actual) || input.Bytes != int64(len(content)) || input.MIME != "image/jpeg" || input.SHA256 != digest {
		t.Fatalf("上传快照字节与声明不符：%v", err)
	}
	hgCloseScanTemp(file)
	if _, err := os.Stat(file.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("临时对象未清理：%v", err)
	}
	if _, _, err := hgSpoolScanInput(bytes.NewReader(content), strings.Repeat("0", 64)); !errors.Is(err, hgerrors.HGCommonUnprocessable) {
		t.Fatalf("摘要冲突未拒绝：%v", err)
	}
	bad := []byte("<html>not an image")
	badDigest := sha256.Sum256(bad)
	if _, _, err := hgSpoolScanInput(bytes.NewReader(bad), hex.EncodeToString(badDigest[:])); !errors.Is(err, hgerrors.HGMediaTypeUnsupported) {
		t.Fatalf("非扫描格式未拒绝：%v", err)
	}
}

// TestHGScanProtectedRoutes 验证真实根路由 StripPrefix 链匹配六条动态路由，且缺少 Authorization 时在 Guard 拒绝。
func TestHGScanProtectedRoutes(t *testing.T) {
	HGHandler.ClearModules()
	t.Cleanup(HGHandler.ClearModules)
	module := HGNewScanModule(&HGScanService{})
	HGHandler.RegisterModule(module)
	items := HGScanRouteCatalog()
	root := HGHandler.NewBusinessRootHandler(items)
	if len(items) != 6 {
		t.Fatalf("扫描目录应有六条路由，实际 %d", len(items))
	}
	for _, item := range items {
		target := strings.NewReplacer("{inputId}", hgTestInputID, "{jobId}", hgTestJobID).Replace(item.Path)
		t.Run(item.Method+" "+target, func(t *testing.T) {
			if !item.NeedAuth {
				t.Fatal("扫描路由必须先认证")
			}
			request := httptest.NewRequest(item.Method, target, nil)
			for _, header := range []string{"Content-Type", "X-Device-ID", "X-Client-Type", "X-Client-Version",
				"X-Language", "X-Request-ID", "X-Timestamp", "X-Signature"} {
				request.Header.Set(header, "scan-local-test")
			}
			request.Header.Set("X-API-Version", "v1")
			request.Header.Set("Accept", HGResponse.HGBusinessMediaType)
			recorder := httptest.NewRecorder()
			root.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("预期认证阻断且禁止缓存，实际 %d %s", recorder.Code, recorder.Body)
			}
		})
	}
	head := httptest.NewRecorder()
	root.ServeHTTP(head, httptest.NewRequest(http.MethodHead, hgScanBasePath+"/jobs/"+hgTestJobID, nil))
	if head.Code != http.StatusMethodNotAllowed {
		t.Fatalf("目录未声明 HEAD，实际 %d", head.Code)
	}
}

// TestHGScanScopedDownload 验证下载层只按已验证账号查询；数据库无同 owner 行时不能打开任何对象。
func TestHGScanScopedDownload(t *testing.T) {
	db, mocked := hgNewScanSQLMock(t)
	mocked.ExpectQuery(regexp.QuoteMeta(SQL.HGScanReadJobSQL)).WithArgs(hgTestOwner, hgTestJobID).WillReturnError(sql.ErrNoRows)
	handler := hgScanHandler{backend: &HGScanService{repo: hgScanRepository{db: db}}, downloads: make(chan struct{}, 1)}
	request := httptest.NewRequest(http.MethodGet, "/jobs/"+hgTestJobID+"/result", nil)
	request.SetPathValue("jobId", hgTestJobID)
	request.Header.Set("Accept", HGResponse.HGBusinessMediaType)
	request.Header.Set("X-User-ID", "other-owner")
	ctx := context.WithValue(request.Context(), HGUserJWT.UserIDKey, &HGUserService.HGClaims{UserID: hgTestOwner})
	recorder := httptest.NewRecorder()
	handler.hgDownload(recorder, request.WithContext(ctx))
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "COMMON_NOT_FOUND") {
		t.Fatalf("跨归属应与不存在等价，实际 %d %s", recorder.Code, recorder.Body)
	}
}

type hgScanTestAssets struct {
	writes int // 仅记录可信调度器提交的暂存输出数量。
}

func (a *hgScanTestAssets) HGPutPrivateScanAsset(context.Context, HGScanAssetMeta, io.ReadSeeker) error {
	a.writes++
	return nil
}
func (a *hgScanTestAssets) HGOpenPrivateScanAsset(context.Context, HGScanAssetMeta) (io.ReadCloser, error) {
	return nil, errors.New("此用例不应打开对象")
}
func (a *hgScanTestAssets) HGDeletePrivateScanAsset(context.Context, string, string) error {
	return errors.New("此用例必须保留回收预登记")
}

// TestHGScanStaleLeasePreservesCleanup 模拟删除或其他 Worker 抢租约后的迟到提交。
func TestHGScanStaleLeasePreservesCleanup(t *testing.T) {
	db, mocked := hgNewScanSQLMock(t)
	assets := &hgScanTestAssets{}
	service := &HGScanService{repo: hgScanRepository{db: db}, assets: assets}
	bytesWritten := []byte("test-placeholder-png")
	digest := sha256.Sum256(bytesWritten)
	lease := HGScanLease{JobID: hgTestJobID, Token: "old-lease", Spec: HGScanJobSpec{Operation: "convert"}}
	mocked.ExpectExec(regexp.QuoteMeta(SQL.HGScanStageObjectSQL)).WithArgs(sqlmock.AnyArg(), hgScanResultPurpose, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mocked.ExpectBegin()
	mocked.ExpectExec(regexp.QuoteMeta(SQL.HGScanFinishJobSQL)).
		WithArgs(sqlmock.AnyArg(), "image/png", int64(len(bytesWritten)), digest[:], hgTestJobID, lease.Token).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mocked.ExpectRollback()
	err := service.HGCompleteScanJob(context.Background(), lease, HGScanUpload{
		SHA256: digest, Bytes: int64(len(bytesWritten)), MIME: "image/png", Reader: bytes.NewReader(bytesWritten),
	})
	if !errors.Is(err, hgerrors.HGCommonConflict) || assets.writes != 1 {
		t.Fatalf("旧租约产物不得发布并须保留回收记录：%v", err)
	}
}

// TestHGScanRevokedUploadCannotPublish 验证并发 DELETE 撤销预留后，迟到的对象写完也不能提交或扣额度。
func TestHGScanRevokedUploadCannotPublish(t *testing.T) {
	db, mocked := hgNewScanSQLMock(t)
	repo := hgScanRepository{db: db}
	asset := "50000000-0000-4000-8000-000000000003"
	mocked.ExpectBegin()
	mocked.ExpectExec(regexp.QuoteMeta(SQL.HGScanPublishInputSQL)).WithArgs(hgTestOwner, hgTestInputID, asset).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mocked.ExpectRollback()
	if err := repo.hgPublishScanInput(context.Background(), hgTestOwner, hgTestInputID, asset, 40); !errors.Is(err, hgerrors.HGCommonConflict) {
		t.Fatalf("已撤销的原件预留不可发布：%v", err)
	}
}

// TestHGScanJobReplay 验证同 owner、同键同参查询原作业，同键改参数不进入事务。
func TestHGScanJobReplay(t *testing.T) {
	db, mocked := hgNewScanSQLMock(t)
	repository := hgScanRepository{db: db}
	spec := HGScanJobSpec{Operation: "inspect", Pipeline: hgScanPipeline, InputID: hgTestInputID}
	_, digest, _, err := hgScanSnapshot(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, same := range []bool{true, false} {
		mocked.ExpectQuery(regexp.QuoteMeta(SQL.HGScanReadJobRetrySQL)).WithArgs(hgTestOwner, "request-one").
			WillReturnRows(sqlmock.NewRows([]string{"job_id", "operation", "state", "progress", "expires_at", "result_asset_id", "result_mime",
				"result_bytes", "result_sha256", "error_key", "failed_page", "request_hash"}).
				AddRow(hgTestJobID, "inspect", "queued", 0, time.Now().Add(time.Hour), nil, nil, nil, nil, nil, nil, digest[:]))
		request := spec
		if !same {
			request.Operation, request.SourcePage = "convert", 1
		}
		result, created, err := repository.hgPersistJob(context.Background(), hgTestOwner, "request-one", request)
		if created || (same && (err != nil || result.JobID != hgTestJobID)) || (!same && !errors.Is(err, hgerrors.HGCommonIdempotencyConflict)) {
			t.Fatalf("幂等结果不符合预期：same=%v created=%v err=%v", same, created, err)
		}
	}
}

func hgNewScanSQLMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mocked, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mocked.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		_ = db.Close()
	})
	return db, mocked
}
