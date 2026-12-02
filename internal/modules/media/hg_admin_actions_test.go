package media

import (
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
	HGRouter "MLC_GO/internal/pkg/hg_router"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Permission "MLC_GO/internal/pkg/permission"
	Utils "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const hgAdminActionAsset = "019ac000-0000-7000-8000-000000000001"

type hgAdminReadStub struct {
	key         string        // 签名地址对应的封存键；为空表示没有调用签名。
	ttl         time.Duration // 签名有效期，仅在确实签名后写入。
	disposition string        // 签入的响应头；空字符串代表内联读取。
}

func (s *hgAdminReadStub) hgSignRead(_ context.Context, key string, ttl time.Duration, disposition string) (string, error) {
	s.key, s.ttl, s.disposition = key, ttl, disposition
	return "https://store.example.invalid/preview", nil
}

func TestHGMediaAdminActionsProtectedRoutes(t *testing.T) {
	full := HGRouteCatalog()
	for _, tc := range []struct {
		path string                  // route catalog 中的完整路径。
		verb string                  // 指定唯一 HTTP 方法。
		perm Permission.HGPermission // 独立于盘点读取的操作权限。
	}{
		{hgBasePath + "/admin/assets/preview", http.MethodGet, Permission.HGMediaAssetPreview},
		{hgBasePath + "/admin/assets/download", http.MethodGet, Permission.HGMediaAssetPreview},
		{hgBasePath + "/admin/assets/delete", http.MethodPost, Permission.HGMediaAssetDelete},
		{hgBasePath + "/admin/assets/delete/undo", http.MethodPost, Permission.HGMediaAssetDelete},
	} {
		t.Run(tc.path, func(t *testing.T) {
			match := slices.IndexFunc(full, func(item HGRouter.RouteCatalogItem) bool { return item.Path == tc.path })
			if match < 0 || full[match].Method != tc.verb || !full[match].NeedAuth || full[match].PermissionMatch != HGRouter.HGPermissionMatchAll ||
				!slices.Equal(full[match].Permissions, []Permission.HGPermission{Permission.HGMediaInventoryRead, tc.perm}) {
				t.Fatalf("管理操作缺少独立 IAM 权限: %v", full)
			}
			root := http.NewServeMux()
			root.Handle(hgBasePath+"/", http.StripPrefix(hgBasePath, (&HGModule{handler: HGNewHandler(nil)}).Handler()))
			res := httptest.NewRecorder()
			root.ServeHTTP(res, httptest.NewRequest(tc.verb, tc.path, nil))
			if res.Code != http.StatusBadRequest {
				t.Fatalf("无公共鉴权头应由 Guard 返回 400，结果 %d", res.Code)
			}
			root = http.NewServeMux()
			root.Handle(hgBasePath+"/", http.StripPrefix(hgBasePath, (&HGInventoryModule{handler: HGNewHandler(nil)}).Handler()))
			res = httptest.NewRecorder()
			root.ServeHTTP(res, httptest.NewRequest(tc.verb, tc.path, nil))
			if res.Code != http.StatusNotFound {
				t.Fatalf("无对象存储时不得挂载操作，结果 %d", res.Code)
			}
		})
	}
}

func TestHGMediaAdminPreviewPurposeOwnershipAndReference(t *testing.T) {
	sealed := "sealed/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	for _, tc := range []struct {
		name, purpose, mime, actor, session, bucket, sealed string
		referenced                                          bool
		wantTTL                                             time.Duration
	}{
		{"低敏图", "product_main", "image/jpeg", "admin", "attached", "mlc-temp", sealed, true, 30 * time.Second},
		{"本人草稿视频", "video_source", "video/mp4", "owner", "ready", "mlc-temp", sealed, false, 5 * time.Minute},
		{"本人草稿音频", "chat_audio", "audio/ogg", "owner", "ready", "mlc-temp", sealed, false, 5 * time.Minute},
		{"他人私有音频", "chat_audio", "audio/ogg", "admin", "ready", "mlc-temp", sealed, false, 0},
		{"已绑定私有音频", "chat_audio", "audio/ogg", "owner", "attached", "mlc-temp", sealed, true, 0},
		{"已存在业务引用", "video_source", "video/mp4", "owner", "ready", "mlc-temp", sealed, true, 0},
		{"身份凭证", "user_identity", "image/jpeg", "owner", "ready", "mlc-temp", sealed, false, 0},
		{"PDF 只允许走下载", "support_evidence", "application/pdf", "owner", "ready", "mlc-temp", sealed, false, 0},
		{"错误封存存储", "product_main", "image/jpeg", "admin", "ready", "other-bucket", sealed, false, 0},
		{"错误封存对象", "product_main", "image/jpeg", "admin", "ready", "mlc-temp", "sealed/00000000000000000000000000000000", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			signer := &hgAdminReadStub{}
			service := &HGService{db: db, bucket: "mlc-temp", previewRead: signer}
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminPreviewSQL)).WithArgs(hgAdminActionAsset).
				WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "status", "bucket", "sealed", "session", "referenced"}).
					AddRow("owner", tc.purpose, tc.mime, "ready", tc.bucket, tc.sealed, tc.session, tc.referenced))
			result, err := service.hgReadAdminAsset(context.Background(), tc.actor, hgAdminActionAsset, false)
			if tc.wantTTL == 0 {
				if !errors.Is(err, HGErrNotFound) || result.URL != "" || signer.key != "" {
					t.Fatalf("拒绝场景不得签名，结果=%+v，错误=%v", result, err)
				}
			} else if err != nil || result.URL == "" || result.MIME != tc.mime ||
				signer.key != sealed || signer.ttl != tc.wantTTL || signer.disposition != "" || result.ExpiresIn != int(tc.wantTTL.Seconds()) {
				t.Fatalf("签名结果或有效期不符，结果=%+v，错误=%v", result, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGMediaAdminDownloadOnlyReviewedUnboundOwnedFiles(t *testing.T) {
	sealed := "sealed/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	for _, tc := range []struct {
		name                         string // 子测试说明。
		purpose, contentType         string // 资源用途和声明 MIME，必须命中附件白名单。
		actor, status, sessionStatus string // 调用者、资源状态及会话状态。
		referenced                   bool   // 存在任一业务引用即不可签名。
		wantExt                      string // 期望文件扩展名；空字符串表示拒绝。
	}{
		{"本人客服 PDF 草稿", "support_evidence", "application/pdf", "owner", "ready", "ready", false, "pdf"},
		{"本人聊天 ZIP 草稿", "chat_file", "application/zip", "owner", "ready", "ready", false, "zip"},
		{"其他人客服 PDF", "support_evidence", "application/pdf", "admin", "ready", "ready", false, ""},
		{"会话已绑定", "chat_file", "application/pdf", "owner", "ready", "attached", false, ""},
		{"存在业务引用", "chat_file", "application/pdf", "owner", "ready", "ready", true, ""},
		{"未通过审核", "chat_file", "application/pdf", "owner", "failed", "failed", false, ""},
		{"实名认证 PDF", "user_identity", "application/pdf", "owner", "ready", "ready", false, ""},
		{"客服视频不作为附件", "support_evidence", "video/mp4", "owner", "ready", "ready", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			signer := &hgAdminReadStub{}
			service := &HGService{db: db, bucket: "mlc-temp", previewRead: signer}
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminPreviewSQL)).WithArgs(hgAdminActionAsset).
				WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "status", "bucket", "sealed", "session", "referenced"}).
					AddRow("owner", tc.purpose, tc.contentType, tc.status, "mlc-temp", sealed, tc.sessionStatus, tc.referenced))
			result, err := service.hgReadAdminAsset(context.Background(), tc.actor, hgAdminActionAsset, true)
			if tc.wantExt == "" {
				if !errors.Is(err, HGErrNotFound) || result.URL != "" || signer.key != "" {
					t.Fatalf("拒绝场景不得签名，错误=%v", err)
				}
			} else {
				kind, params, dispositionErr := mime.ParseMediaType(signer.disposition)
				if err != nil || result.URL == "" || result.MIME != tc.contentType || result.ExpiresIn != 30 ||
					signer.key != sealed || signer.ttl != 30*time.Second || dispositionErr != nil ||
					kind != "attachment" || params["filename"] != "asset-"+hgAdminActionAsset+"."+tc.wantExt {
					t.Fatalf("附件授权不符，错误=%v，附件响应头=%q", err, signer.disposition)
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGMediaAdminDownloadResponseIsNotCacheable(t *testing.T) {
	db, mock := hgMockDB(t)
	sealed := "sealed/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminPreviewSQL)).WithArgs(hgAdminActionAsset).
		WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "status", "bucket", "sealed", "session", "referenced"}).
			AddRow("owner", "chat_file", "application/pdf", "ready", "mlc-temp", sealed, "ready", false))
	handler := HGNewHandler(&HGService{db: db, bucket: "mlc-temp", previewRead: &hgAdminReadStub{}})
	req := httptest.NewRequest(http.MethodGet, hgBasePath+"/admin/assets/download?asset_id="+hgAdminActionAsset, nil)
	ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "owner"})
	res := httptest.NewRecorder()
	handler.hgAdminDownload(res, req.WithContext(ctx))
	var body struct {
		Result map[string]any `json:"result"` // 前端默认协议的成功载荷，使用 download_url 而不是 preview_url。
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" ||
		body.Result["download_url"] == nil || body.Result["preview_url"] != nil ||
		body.Result["mime_type"] != "application/pdf" || body.Result["expires_in"] != float64(30) {
		t.Fatal("下载接口的状态、缓存控制或响应字段不符合协议")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGMediaDownloadSignsAttachmentResponseHeaders(t *testing.T) {
	store, err := HGNewSeaweedStore("https://store.example.invalid", "test", "mlc-temp", "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	key := "sealed/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	const disposition = "attachment; filename=asset.pdf"
	raw, err := store.hgSignRead(context.Background(), key, 30*time.Second, disposition)
	if err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(raw)
	if err != nil {
		t.Fatal("附件授权不是有效 URL")
	}
	query := link.Query()
	if query.Get("response-content-disposition") != disposition ||
		query.Get("response-cache-control") != "private, no-store" || query.Get("X-Amz-Expires") != "30" ||
		query.Get("X-Amz-Signature") == "" {
		t.Fatal("对象存储 URL 未包含附件响应头、缓存控制或短期签名")
	}
}

func TestHGMediaAdminDeleteQueuesAndAuditsOrLeavesStateUnchanged(t *testing.T) {
	key := "quarantine/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	sealed := "sealed/" + strings.ReplaceAll(hgAdminActionAsset, "-", "")
	for _, tc := range []struct {
		name, status, purpose, actor string
		protected, referenced        bool
		want                         error
	}{
		{"入队", "ready", "product_main", "admin", false, false, nil},
		{"本人草稿音频", "ready", "chat_audio", "owner", false, false, nil},
		{"本人普通附件", "ready", "support_evidence", "owner", false, false, nil},
		{"他人普通附件", "ready", "support_evidence", "admin", false, false, HGErrNotFound},
		{"本人附件仍有引用", "ready", "support_evidence", "owner", false, true, HGErrConflict},
		{"本人附件未通过审核", "failed", "support_evidence", "owner", false, false, HGErrConflict},
		{"实名认证文件", "ready", "user_identity", "owner", false, false, HGErrNotFound},
		{"重复请求", "deleting", "product_main", "admin", false, false, nil},
		{"仍有引用", "ready", "product_main", "admin", false, true, HGErrConflict},
		{"解绑保护期内", "ready", "product_main", "admin", true, false, HGErrConflict},
		{"审核中", "processing", "product_main", "admin", false, false, HGErrConflict},
		{"他人的私有音频", "ready", "chat_audio", "admin", false, false, HGErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			service := &HGService{db: db, bucket: "mlc-temp", sealed: &hgFakeSealed{}}
			contentType := "image/jpeg" // 低敏图沿用旧规则；附件删除按 MIME 和用途一并授权。
			switch tc.purpose {
			case "support_evidence", "user_identity":
				contentType = "application/pdf"
			case "chat_audio":
				contentType = "audio/ogg"
			}
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteSessionSQL)).WithArgs(hgAdminActionAsset).
				WillReturnRows(sqlmock.NewRows([]string{"id", "owner", "purpose", "mime", "key", "status", "protected"}).
					AddRow("upload", "owner", tc.purpose, contentType, key, tc.status, tc.protected))
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteAssetSQL)).WithArgs(hgAdminActionAsset).
				WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "key", "bucket", "status", "sealed"}).
					AddRow("owner", tc.purpose, contentType, key, "mlc-temp", tc.status, sealed))
			switch {
			case tc.referenced:
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaHasRefSQL)).WithArgs(hgAdminActionAsset).
					WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))
				mock.ExpectRollback()
			case tc.want != nil:
				mock.ExpectRollback()
			case tc.status == "deleting":
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminUndoDeadlineSQL)).WithArgs(hgAdminActionAsset).
					WillReturnRows(sqlmock.NewRows([]string{"deadline"}).AddRow(1796200000000))
				mock.ExpectRollback()
			default:
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaHasRefSQL)).WithArgs(hgAdminActionAsset).WillReturnError(sql.ErrNoRows)
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaExpireAssetSQL)).WithArgs(hgAdminActionAsset).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaExpireSessionSQL)).WithArgs("upload").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaAdminDeleteQueueSQL)).
					WithArgs(hgAdminActionAsset, "mlc-temp", key, hgAdminActionAsset, "mlc-temp", sealed).WillReturnResult(sqlmock.NewResult(1, 2))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
					WithArgs(tc.actor, "media.asset.delete", "media_asset", hgAdminActionAsset, "test-request", `{"status":"deleting","purge_asset":true,"previous_status":"`+tc.status+`"}`).
					WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminUndoDeadlineSQL)).WithArgs(hgAdminActionAsset).
					WillReturnRows(sqlmock.NewRows([]string{"deadline"}).AddRow(1796200000000))
				mock.ExpectCommit()
			}
			result, err := service.hgDeleteAdminAsset(Utils.InjectTID(context.Background(), "test-request"), tc.actor, hgAdminActionAsset)
			if !errors.Is(err, tc.want) || tc.want == nil && (result.AssetID != hgAdminActionAsset || result.Status != "deleting" || result.UndoUntil != 1796200000000) {
				t.Fatalf("删除结果=%+v，错误=%v，期望错误=%v", result, err, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGMediaAdminDeleteCompletedAsset(t *testing.T) {
	asset := hgAdminActionAsset
	suffix := strings.ReplaceAll(asset, "-", "")
	key, sealed := "quarantine/"+suffix, "sealed/"+suffix
	for _, tc := range []struct {
		name, purpose, mime, actor string
		assetExists, managed       bool
		want                       error
	}{
		{"重复请求仍返回完成", "product_main", "image/jpeg", "admin", false, true, nil},
		{"缺失记录没有硬删除证明", "product_main", "image/jpeg", "admin", false, false, HGErrNotFound},
		{"删除他人私有附件仍拒绝", "chat_file", "application/pdf", "admin", false, true, HGErrNotFound},
		{"重提历史管理删除时补删主记录", "product_main", "image/jpeg", "admin", true, true, nil},
		{"自动过期记录仍保留", "product_main", "image/jpeg", "admin", true, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			service := &HGService{db: db, bucket: "mlc-temp", sealed: &hgFakeSealed{}}
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteSessionSQL)).WithArgs(asset).
				WillReturnRows(sqlmock.NewRows([]string{"id", "owner", "purpose", "mime", "key", "status", "protected"}).
					AddRow("upload", "owner", tc.purpose, tc.mime, key, "deleted", false))
			assetQuery := mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteAssetSQL)).WithArgs(asset)
			switch {
			case tc.assetExists:
				assetQuery.WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "key", "bucket", "status", "sealed"}).
					AddRow("owner", tc.purpose, tc.mime, key, "mlc-temp", "deleted", sealed))
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteHistorySQL)).
					WithArgs(asset).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.managed))
			default:
				assetQuery.WillReturnError(sql.ErrNoRows)
				if tc.purpose != "chat_file" {
					mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminPurgeRequestedSQL)).
						WithArgs(asset).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.managed))
				}
			}
			if tc.assetExists && tc.managed {
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminPurgeDoneObjectsSQL)).WithArgs(asset, "mlc-temp", key, sealed).
					WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaAdminPurgeAssetSQL)).WithArgs(asset, "deleted", asset).
					WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).
					WithArgs(tc.actor, "media.asset.delete", "media_asset", asset, "test-request", `{"status":"deleted","purge_asset":true}`).
					WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaMarkFinalizedSQL)).WithArgs(asset).WillReturnResult(sqlmock.NewResult(0, 0))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			result, err := service.hgDeleteAdminAsset(Utils.InjectTID(context.Background(), "test-request"), tc.actor, asset)
			if !errors.Is(err, tc.want) || tc.want == nil && (result.AssetID != asset || result.Status != "deleted") {
				t.Fatalf("删除结果=%+v，错误=%v，期望错误=%v", result, err, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHGMediaAdminRejectsLegacyIDsBeforeStorageLookup(t *testing.T) {
	service := &HGService{}
	for _, id := range []string{"123", strings.ReplaceAll(hgAdminActionAsset, "-", ""), "00000000-0000-0000-0000-000000000000"} {
		if _, err := service.hgDeleteAdminAsset(context.Background(), "admin", id); !errors.Is(err, HGErrInvalid) {
			t.Fatalf("旧 ID 未在入口拒绝：%v", err)
		}
		for _, attachment := range []bool{false, true} {
			if _, err := service.hgReadAdminAsset(context.Background(), "admin", id, attachment); !errors.Is(err, HGErrInvalid) {
				t.Fatalf("旧 ID 未在入口拒绝：%v", err)
			}
		}
	}
}
