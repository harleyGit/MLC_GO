package membership_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/events"
	member "MLC_GO/internal/events/membership"
	runtime "MLC_GO/internal/infrastructure/kafka"
	"MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/outbox"
	kafka "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"github.com/go-sql-driver/mysql"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type hgOutboxKafkaProducer struct{}

func (hgOutboxKafkaProducer) Send(ctx context.Context, topic, key string, payload []byte) error {
	return kafka.HGSendBusinessEventBytes(ctx, topic, key, payload)
}

// TestHGGrowthConsumerKafkaRecovery 用独立用户及会话临时表验证真实投递、重启和重放。
func TestHGGrowthConsumerKafkaRecovery(t *testing.T) {
	if os.Getenv("MLC_MEMBERSHIP_KAFKA_INTEGRATION") != "1" {
		t.Skip("需要专用隔离 Kafka")
	}
	socket, err := filepath.EvalSymlinks(os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET"))
	broker := os.Getenv("MLC_MEMBERSHIP_TEST_KAFKA_ADDR")
	if err != nil || filepath.Base(socket) != "m.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(socket)), "mlc-membership.") || broker != "127.0.0.1:49195" || kafka.HGClient() != nil {
		t.Fatal("需要独立 MySQL 和 Kafka 验收环境")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	dsn := mysql.Config{User: "root", Net: "unix", Addr: socket, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var isolated bool
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureIsolatedSQL, filepath.Join(filepath.Dir(socket), "mysql")+"/").Scan(&isolated); err != nil || !isolated {
		t.Fatal("未确认隔离实例", err)
	}
	user := util.GenerateBusinessID("HG_KAFKA_USER")
	if _, err := db.ExecContext(ctx, q.InsertUserSQL, user, user, nil, nil, "fixture", "fixture"); err != nil {
		t.Fatal(err)
	}
	// 临时表只对这个连接可见，关闭连接自动释放。消费端使用独立连接写入真实 Outbox。
	for _, ddl := range []string{q.HGMembershipKafkaFixtureTemplateSQL, q.HGMembershipKafkaFixtureTemporaryOutboxSQL} {
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	authority, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	const topic = "mlc-membership-outbox-p04"
	cfg := kafka.HGClusterConfig{Brokers: []string{broker}, Topics: []string{topic}, Acks: kafka.HGAcksAll, Consumers: kafka.HGConsumerGroupConfigs{MembershipGrowth: kafka.HGConsumerConfig{Enabled: true, GroupID: util.GenerateBusinessID("hg-member-group")}}}
	if err := kafka.HGInitKafka(kafka.HGKafkaClusterConfig{Business: cfg}); err != nil {
		t.Fatal(err)
	}
	defer kafka.HGCloseKafka()
	box := outbox.NewRepository(db, topic)
	dispatcher := outbox.NewDispatcher(box, hgOutboxKafkaProducer{})
	repo := repository.HGNewRepository(authority, topic)
	send := func(source string) *kgo.Record {
		t.Helper()
		fact := member.HGGrowthQualified{EventMeta: events.NewEventMeta(ctx), UserID: user, RuleCode: "video_like", SourceType: "VIDEO", SourceID: source, OccurredAt: time.Now().UTC()}
		if err := box.Save(ctx, fact); err != nil {
			t.Fatal(err)
		}
		if err := dispatcher.DispatchOnce(ctx, 1); err != nil {
			t.Fatal(err)
		}
		var raw []byte
		if err := db.QueryRowContext(ctx, q.HGMembershipKafkaFixturePublishedSQL, user).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		record, err := kafka.HGClient().ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(user), Value: raw}).First()
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	for iteration := 1; iteration <= 2; iteration++ {
		record := send(util.GenerateBusinessID("VIDEO"))
		worker, err := runtime.NewRuntime(ctx, cfg, runtime.RuntimeDependencies{MembershipGrowth: repo, MembershipZone: time.UTC})
		if err != nil {
			t.Fatal(err)
		}
		worker.Start()
		deadline := time.Now().Add(12 * time.Second)
		request := kmsg.NewPtrOffsetFetchRequest()
		request.Group = cfg.Consumers.MembershipGrowth.GroupID
		request.Topics = []kmsg.OffsetFetchRequestTopic{{Topic: topic, Partitions: []int32{record.Partition}}}
		var committed bool
		for time.Now().Before(deadline) {
			response, err := request.RequestWith(ctx, kafka.HGClient())
			if err != nil {
				worker.Close()
				t.Fatal(err)
			}
			var offset int64 = -1
			if len(response.Groups) == 1 && response.Groups[0].ErrorCode == 0 {
				topics := response.Groups[0].Topics
				if len(topics) == 1 && len(topics[0].Partitions) == 1 && topics[0].Partitions[0].ErrorCode == 0 {
					offset = topics[0].Partitions[0].Offset
				}
			} else if len(response.Topics) == 1 && len(response.Topics[0].Partitions) == 1 && response.Topics[0].Partitions[0].ErrorCode == 0 {
				offset = response.Topics[0].Partitions[0].Offset
			}
			if offset > record.Offset {
				committed = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		worker.Close()
		if !committed {
			t.Fatal("重放事件的消费位点未提交")
		}
		var ledgers, inbox, counters, emitted int
		if err := authority.QueryRowContext(ctx, q.HGMembershipFixtureCountsSQL, user, user, user, user).Scan(&ledgers, &inbox, &counters, &emitted); err != nil || ledgers != iteration || inbox != iteration || emitted != iteration || counters != 1 {
			t.Fatalf("消费实例 %d：流水 %d，Inbox %d，计数 %d，事件 %d，错误 %v", iteration, ledgers, inbox, counters, emitted, err)
		}
		t.Logf("同组第 %d 个实例已消费，累计 %d 笔奖励", iteration, ledgers)
	}
}
