package membership_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"MLC_GO/internal/events"
	membershipevents "MLC_GO/internal/events/membership"
	HGKafkaRuntime "MLC_GO/internal/infrastructure/kafka"
	"MLC_GO/internal/modules/membership/repository"
	kafka "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/go-sql-driver/mysql"
	"github.com/twmb/franz-go/pkg/kgo"
)

const hgKafkaFixtureUser = "HGUSR_01JZ4M9T5P4P4CH7B4Y4QXAK8B"

func hgKafkaQualifiedEvent(source string) (events.EventEnvelope, membershipevents.HGGrowthQualified) {
	fact := membershipevents.HGGrowthQualified{
		EventMeta: events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: time.Now().UnixMilli()},
		UserID:    hgKafkaFixtureUser, RuleCode: "video_like", SourceType: "VIDEO",
		SourceID: source, OccurredAt: time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC),
	}
	envelope, err := events.NewEnvelope(fact)
	if err != nil {
		panic(err)
	}
	return envelope, fact
}

// TestHGGrowthConsumerKafkaRecovery 由专用隔离进程执行：真实 broker 重复事件、消费者重启和 MySQL 权威恢复。
func TestHGGrowthConsumerKafkaRecovery(t *testing.T) {
	if os.Getenv("MLC_MEMBERSHIP_KAFKA_INTEGRATION") != "1" {
		t.Skip("只有专用隔离 Kafka 验收进程调用")
	}
	broker, group, socket := os.Getenv("MLC_MEMBERSHIP_TEST_KAFKA_ADDR"), os.Getenv("MLC_MEMBERSHIP_TEST_KAFKA_GROUP"), os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET")
	if broker == "" || group == "" || socket == "" || kafka.HGClient() != nil {
		t.Fatal("需要专用隔离 broker、socket 与消费组")
	}
	dsn := mysql.Config{User: "root", Net: "unix", Addr: socket, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := kafka.HGKafkaClusterConfig{Business: kafka.HGClusterConfig{
		Brokers: []string{broker}, Topics: []string{"mlc-membership-kafka"}, Acks: kafka.HGAcksAll,
		Consumers: kafka.HGConsumerGroupConfigs{MembershipGrowth: kafka.HGConsumerConfig{Enabled: true, GroupID: group}},
	}}
	if err := kafka.HGInitKafka(cfg); err != nil {
		t.Fatal(err)
	}
	defer kafka.HGCloseKafka()
	zone := time.FixedZone("Asia/Shanghai", 8*3600)
	switch os.Getenv("MLC_MEMBERSHIP_KAFKA_STAGE") {
	case "produce":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		envelope, fact := hgKafkaQualifiedEvent("kafka-video-source-one")
		for range 2 {
			if err := kafka.HGClient().ProduceSync(ctx, &kgo.Record{Topic: "mlc-membership-kafka", Key: []byte(envelope.EventKey), Value: mustJSON(t, envelope)}).FirstErr(); err != nil {
				t.Fatal(err)
			}
		}
		fact.SourceID = "kafka-video-source-two"
		envelope, _ = hgKafkaQualifiedEvent(fact.SourceID)
		for range 2 {
			if err := kafka.HGClient().ProduceSync(ctx, &kgo.Record{Topic: "mlc-membership-kafka", Key: []byte(envelope.EventKey), Value: mustJSON(t, envelope)}).FirstErr(); err != nil {
				t.Fatal(err)
			}
		}
		t.Log("已向隔离 broker 投递两笔业务及两次重复事件")
	case "consume":
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		repo := repository.HGNewRepository(db, "mlc-membership-kafka")
		var baseLedgers, baseInbox int
		_ = db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureLedgerCountSQL, hgKafkaFixtureUser).Scan(&baseLedgers)
		_ = db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureInboxCountSQL, hgKafkaFixtureUser).Scan(&baseInbox)
		// 使用主应用同一个 Runtime，顺序启动两个独立消费进程上下文，并在第一个提交第一笔后停掉。
		for restart := 0; restart < 2; restart++ {
			consumerCfg := cfg.Business
			consumerCfg.Consumers.MembershipGrowth.GroupID = group
			worker, err := HGKafkaRuntime.NewRuntime(ctx, consumerCfg, HGKafkaRuntime.RuntimeDependencies{MembershipGrowth: repo, MembershipZone: zone})
			if err != nil {
				t.Fatal(err)
			}
			worker.Start()
			var ledgers, inbox, counters int
			deadline := time.Now().Add(12 * time.Second)
			want := baseLedgers + 2
			if restart == 0 {
				want = baseLedgers + 1
			}
			for time.Now().Before(deadline) {
				err = db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureLedgerCountSQL, hgKafkaFixtureUser).Scan(&ledgers)
				if err == nil && ledgers >= want {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			// 首个实例读到两笔后关闭，第二个重启实例必须识别已提交业务。
			if restart == 0 {
				deadline = time.Now().Add(6 * time.Second)
				for time.Now().Before(deadline) {
					_ = db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureLedgerCountSQL, hgKafkaFixtureUser).Scan(&ledgers)
					if ledgers >= baseLedgers+2 {
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
			}
			worker.Close()
			err = db.QueryRowContext(ctx, q.HGMembershipFixtureCountsSQL, hgKafkaFixtureUser, hgKafkaFixtureUser, hgKafkaFixtureUser, hgKafkaFixtureUser).
				Scan(&ledgers, &inbox, &counters, new(int))
			// 两个独立视频点赞各发 1 EXP，同日该规则累计发放不超过上限 5；第二次重放不再增加。
			if err != nil || ledgers != baseLedgers+2 || inbox != baseInbox+2 || counters != 1 {
				t.Fatalf("重启 %d 后成长事实重复或丢失：流水=%d Inbox=%d 日计数=%d err=%v", restart, ledgers, inbox, counters, err)
			}
			t.Logf("消费者实例 %d 退出后：流水=%d Inbox=%d 日计数=%d", restart+1, ledgers, inbox, counters)
		}
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
