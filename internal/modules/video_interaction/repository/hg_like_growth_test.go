package VideoInteractionRepositoryPackage

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	InteractionConsumerPackage "MLC_GO/internal/consumer/interaction"
	"MLC_GO/internal/events"
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/spf13/viper"
)

func TestHGSaveLikeGrowthWritesBusinessOutbox(t *testing.T) {
	prevEnv := viper.GetString("runtime.loaded_env")
	viper.Set("runtime.loaded_env", "debug")
	t.Setenv("SERVER_ENV", "debug")
	t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
	t.Cleanup(func() { viper.Set("runtime.loaded_env", prevEnv) })

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewRepositoryWithTopic(db, "mlc-membership-like-test")
	stamp := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC).UnixMilli()
	payload, _ := json.Marshal(events.EventMeta{Version: 1, SourceService: "mlc-go", Timestamp: stamp})
	event := InteractionConsumerPackage.PersistedEvent{EventID: "like-evt-1", SubmissionID: "sub-1", ActorUserID: "user-1", Action: "like", Active: true, Payload: string(payload)}

	mock.ExpectBegin()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(SQLQueriesPackage.HGSelectVideoLikeGrowthTargetSQL)).WithArgs("sub-1").
		WillReturnRows(sqlmock.NewRows([]string{"submission_id"}).AddRow("sub-1"))
	mock.ExpectExec(regexp.QuoteMeta(SQLQueriesPackage.InsertOutboxEventSQL)).WithArgs(
		sqlmock.AnyArg(), "membership.growth.qualified", "user-1", "mlc-membership-like-test", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	if err := repo.hgSaveLikeGrowth(context.Background(), tx, event); err != nil {
		t.Fatal(err)
	}
	mock.ExpectCommit()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
