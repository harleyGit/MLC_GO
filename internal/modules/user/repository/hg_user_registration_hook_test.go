package repository

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"

	UserModelsPackage "MLC_GO/internal/modules/user/model"
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGUserRepoInsertRegistrationTransaction(t *testing.T) {
	t.Run("后置失败回滚且保留主键不变", func(t *testing.T) {
		hgDB, hgMock, hgErr := sqlmock.New()
		if hgErr != nil {
			t.Fatal(hgErr)
		}
		defer hgDB.Close()
		hgExpected := errors.New("后置写入失败")
		hgMock.ExpectBegin()
		hgMock.ExpectExec(regexp.QuoteMeta(SQLQueriesPackage.InsertUserSQL)).
			WillReturnResult(sqlmock.NewResult(91, 1))
		// 会员初始化 SQL 注册在同一事务内执行。
		hgMock.ExpectExec(regexp.QuoteMeta(SQLQueriesPackage.HGMembershipProfileInitSQL)).WithArgs("HGREG_test").
			WillReturnError(hgExpected)
		hgMock.ExpectRollback()
		hgRepo := HGNewUserRepoWithRegistrationHook(hgDB, func(ctx context.Context, tx *sql.Tx, userID string) error {
			if userID != "HGREG_test" {
				t.Fatalf("传入了非预期的业务用户 ID：%s", userID)
			}
			_, err := tx.ExecContext(ctx, SQLQueriesPackage.HGMembershipProfileInitSQL, userID)
			return err
		})

		hgUser := &UserModelsPackage.HGUserModel{UserID: sql.NullString{String: "HGREG_test", Valid: true}}
		hgErr = hgRepo.Insert(context.Background(), hgUser)
		if !errors.Is(hgErr, hgExpected) || hgUser.ID != 0 {
			t.Fatalf("预期回滚并保留未提交状态，ID=%d，错误=%v", hgUser.ID, hgErr)
		}
		if hgErr = hgMock.ExpectationsWereMet(); hgErr != nil {
			t.Fatal(hgErr)
		}
	})

	t.Run("业务ID缺失时不开启事务", func(t *testing.T) {
		hgDB, hgMock, hgErr := sqlmock.New()
		if hgErr != nil {
			t.Fatal(hgErr)
		}
		defer hgDB.Close()
		hgCalled := false
		hgRepo := HGNewUserRepoWithRegistrationHook(hgDB, func(context.Context, *sql.Tx, string) error {
			hgCalled = true
			return nil
		})
		if err := hgRepo.Insert(context.Background(), &UserModelsPackage.HGUserModel{}); err == nil || hgCalled {
			t.Fatalf("缺失业务 ID 未在事务前拒绝：hook=%v err=%v", hgCalled, err)
		}
		if err := hgMock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}
