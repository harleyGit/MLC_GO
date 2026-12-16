package repository

import (
	"context"
	"regexp"
	"strings"
	"testing"

	SQL "MLC_GO/internal/pkg/mysql/queries"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGSaveUploadedAvatarQueuesExactPreviousObject(t *testing.T) {
	const (
		hgUser = "avatar-owner"
		hgKey  = "ua/b7/1.png"
		hgURL  = "http://localhost:8080/uploads/" + hgKey
	)
	hgScope := strings.Repeat("a", 64)
	for hgOldRef, hgOldKey := range map[string]string{
		"hg_user_20260101120000_001.png": "user/hg_user_20260101120000_001.png",
		"0.png":                          "ua/202601/21/0.png",
		"ua/21/0.png":                    "ua/21/0.png",
	} {
		t.Run(hgOldRef, func(t *testing.T) {
			hgDB, hgMock, hgErr := sqlmock.New()
			if hgErr != nil {
				t.Fatal(hgErr)
			}
			defer hgDB.Close()

			hgMock.ExpectBegin()
			hgMock.ExpectQuery(regexp.QuoteMeta(SQL.HGUserAvatarLockSQL)).WithArgs(hgUser).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
			hgMock.ExpectQuery(regexp.QuoteMeta(SQL.HGUserUploadedAvatarSQL)).WithArgs(hgUser).
				WillReturnRows(sqlmock.NewRows([]string{"file_name", "storage_scope"}).AddRow(hgOldRef, hgScope))
			hgMock.ExpectExec(regexp.QuoteMeta(SQL.HGUserAvatarReplaceSQL)).WithArgs(hgKey, hgScope, hgUser).
				WillReturnResult(sqlmock.NewResult(0, 1))
			hgMock.ExpectExec(regexp.QuoteMeta(SQL.HGAvatarRetireQueueSQL)).WithArgs(hgOldRef, hgUser, hgScope, hgOldKey).
				WillReturnResult(sqlmock.NewResult(1, 1))
			hgMock.ExpectExec(regexp.QuoteMeta(SQL.HGUserAvatarSaveSQL)).WithArgs(hgURL, uint64(12)).
				WillReturnResult(sqlmock.NewResult(0, 1))
			hgMock.ExpectCommit()

			hgDiscard, hgErr := NewUserRepo(hgDB).HGSaveUploadedAvatar(context.Background(), hgUser, hgURL, hgKey, hgScope)
			if hgErr != nil || hgDiscard {
				t.Fatalf("保存新头像失败：是否回收新文件=%t，错误=%v", hgDiscard, hgErr)
			}
			if hgErr = hgMock.ExpectationsWereMet(); hgErr != nil {
				t.Fatal(hgErr)
			}
		})
	}
}
