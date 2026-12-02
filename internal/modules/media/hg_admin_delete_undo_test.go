package media

import (
	UserJWT "MLC_GO/internal/modules/user/middleware"
	UserService "MLC_GO/internal/modules/user/service"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Utils "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGMediaAdminUndoDeleteHTTP(t *testing.T) {
	db, mock := hgMockDB(t)
	handler := HGNewHandler(&HGService{db: db, bucket: "mlc-temp"})
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteSessionSQL)).WithArgs(hgAdminActionAsset).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	for _, tc := range []struct {
		body string // 调用方 JSON，只允许资源 ID 和截止时间。
		code int    // 期待的真实 HTTP 状态码。
	}{
		{`{"asset_id":"` + hgAdminActionAsset + `"}`, http.StatusBadRequest},
		{`{"asset_id":"` + hgAdminActionAsset + `","undo_until_ms":1796200000000,"object_key":"untrusted"}`, http.StatusBadRequest},
		{`{"asset_id":"` + hgAdminActionAsset + `","undo_until_ms":1796200000000}`, http.StatusConflict},
	} {
		req := httptest.NewRequest(http.MethodPost, hgBasePath+"/admin/assets/delete/undo", strings.NewReader(tc.body))
		ctx := context.WithValue(req.Context(), UserJWT.UserIDKey, &UserService.HGClaims{UserID: "admin"})
		res := httptest.NewRecorder()
		handler.hgAdminUndoDelete(res, req.WithContext(ctx))
		if res.Code != tc.code {
			t.Fatalf("撤销接口 HTTP 状态=%d，期望=%d", res.Code, tc.code)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGMediaAdminUndoDelete(t *testing.T) {
	asset := hgAdminActionAsset
	const deadline int64 = 1796200000000
	suffix := strings.ReplaceAll(asset, "-", "")
	key, sealed := "quarantine/"+suffix, "sealed/"+suffix
	for _, tc := range []struct {
		name, purpose, mime, actor string
		before                     any
		locked, removed            int64
		want                       error
	}{
		{"恢复已审核图片", "product_main", "image/jpeg", "admin", "ready", 2, 2, nil},
		{"恢复审核失败图片", "product_main", "image/jpeg", "admin", "failed", 2, 2, nil},
		{"对象任务已领取或进入重试", "product_main", "image/jpeg", "admin", "ready", 1, 0, HGErrConflict},
		{"到期或请求版本已失效则回滚", "product_main", "image/jpeg", "admin", "ready", 2, 0, HGErrConflict},
		{"只撤销新版管理删除", "product_main", "image/jpeg", "admin", nil, 0, 0, HGErrConflict},
		{"不能撤销他人的私有附件", "chat_file", "application/pdf", "admin", nil, 0, 0, HGErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := hgMockDB(t)
			s := &HGService{db: db, bucket: "mlc-temp"}
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteSessionSQL)).WithArgs(asset).
				WillReturnRows(sqlmock.NewRows([]string{"upload_id", "owner", "purpose", "mime", "key", "status", "protected"}).
					AddRow("upload", "owner", tc.purpose, tc.mime, key, "deleting", false))
			mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminDeleteAssetSQL)).WithArgs(asset).
				WillReturnRows(sqlmock.NewRows([]string{"owner", "purpose", "mime", "key", "bucket", "status", "sealed"}).
					AddRow("owner", tc.purpose, tc.mime, key, s.bucket, "deleting", sealed))
			if tc.want != HGErrNotFound {
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminUndoStateSQL)).WithArgs(asset).
					WillReturnRows(sqlmock.NewRows([]string{"previous_status"}).AddRow(tc.before))
			}
			if tc.before != nil {
				rows := sqlmock.NewRows([]string{"job_id"})
				for i := int64(1); i <= tc.locked; i++ {
					rows.AddRow(i)
				}
				mock.ExpectQuery(regexp.QuoteMeta(SQL.HGMediaAdminUndoLockJobsSQL)).WithArgs(s.bucket, key, sealed, asset).WillReturnRows(rows)
			}
			if tc.locked == 2 {
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaAdminUndoDeleteJobsSQL)).
					WithArgs(uint64(1), uint64(2), asset, deadline).WillReturnResult(sqlmock.NewResult(0, tc.removed))
			}
			if tc.want == nil {
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaAdminUndoAssetSQL)).WithArgs(tc.before, asset).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGMediaAdminUndoSessionSQL)).WithArgs(tc.before, asset).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(regexp.QuoteMeta(SQL.HGInsertIAMAudit)).WithArgs(tc.actor, "media.asset.delete.undo", "media_asset", asset,
					"test-request", `{"status":"`+tc.before.(string)+`"}`).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			result, err := s.hgUndoAdminDelete(Utils.InjectTID(context.Background(), "test-request"), tc.actor, asset, deadline)
			if !errors.Is(err, tc.want) || tc.want == nil && (result.AssetID != asset || result.Status != tc.before) {
				t.Fatalf("撤销结果=%+v，错误=%v，期望错误=%v", result, err, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
