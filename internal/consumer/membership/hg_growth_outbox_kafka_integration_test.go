package membership_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"MLC_GO/internal/events"
	membershipevents "MLC_GO/internal/events/membership"
	HGKafkaRuntime "MLC_GO/internal/infrastructure/kafka"
	"MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/outbox"
	kafka "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/go-sql-driver/mysql"
)

type hgOutboxKafkaProducer struct{}

func (hgOutboxKafkaProducer) Send(ctx context.Context, topic, key string, payload []byte) error {
	return kafka.HGSendBusinessEventBytes(ctx, topic, key, payload)
}

// TestHGGrowthOutboxKafkaMySQL 在真实隔离 MySQL 与 Kafka 上验证 Outbox 投递、消费重启及业务幂等。
func TestHGGrowthOutboxKafkaMySQL(t *testing.T) {
	if os.Getenv("MLC_MEMBERSHIP_KAFKA_INTEGRATION") != "1" {
		t.Skip("只有专用隔离 Kafka 验收进程调用")
	}
	socket := os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET")
	dsn := mysql.Config{User: "root", Net: "unix", Addr: socket, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const topic = "mlc-membership-outbox-p04"
	group := "mlc-membership-outbox-p04-group-" + os.Getenv("MLC_MEMBERSHIP_KAFKA_RUN")
	cfg := kafka.HGKafkaClusterConfig{Business: kafka.HGClusterConfig{
		Brokers: []string{os.Getenv("MLC_MEMBERSHIP_TEST_KAFKA_ADDR")}, Topics: []string{topic}, Acks: kafka.HGAcksAll,
		Consumers: kafka.HGConsumerGroupConfigs{MembershipGrowth: kafka.HGConsumerConfig{Enabled: true, GroupID: group}},
	}}
	if err := kafka.HGInitKafka(cfg); err != nil {
		t.Fatal(err)
	}
	defer kafka.HGCloseKafka()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 复用此前已创建的测试用户，只追加唯一业务来源。本用户可能已有历史奖励，以 Inbox/事件增量核对。
	userID := hgKafkaFixtureUser
	box := outbox.NewRepository(db, topic)
	repo := repository.HGNewRepository(db, topic)
	zone := time.FixedZone("Asia/Shanghai", 8*3600)
	before, err := repo.HGProfile(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	var baseline int
	if err := db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureInboxCountSQL, userID).Scan(&baseline); err != nil {
		t.Fatal(err)
	}
	// 三条同用户业务事件进入同一 Outbox topic；Kafka key 均按 userID 分区。
	suffix := os.Getenv("MLC_MEMBERSHIP_KAFKA_RUN")
	for index := 1; index <= 3; index++ {
		event := membershipevents.HGGrowthQualified{EventMeta: events.NewEventMeta(ctx), UserID: userID,
			RuleCode: "video_like", SourceType: "VIDEO", SourceID: "video-" + suffix + "-" + string(rune('a'+index)), OccurredAt: time.Now().UTC()}
		if err := box.Save(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	// 清理由其它模块测试遗留的其它 topic Outbox，避免本轮派发器把它们投到不存在的 broker topic。
	if _, err := db.ExecContext(ctx, q.HGMembershipKafkaFixtureCleanOtherOutboxSQL, topic); err != nil {
		t.Fatal(err)
	}
	dispatcher := outbox.NewDispatcher(box, hgOutboxKafkaProducer{})
	if err := dispatcher.DispatchOnce(ctx, 50); err != nil {
		t.Fatal(err)
	}
	// 同一测试用户写入模拟点赞并重放（已读 Inbox），不伪造平台奖励值。
	for restart := 0; restart < 2; restart++ {
		worker, err := HGKafkaRuntime.NewRuntime(ctx, cfg.Business, HGKafkaRuntime.RuntimeDependencies{MembershipGrowth: repo, MembershipZone: zone})
		if err != nil {
			t.Fatal(err)
		}
		worker.Start()
		deadline := time.Now().Add(10 * time.Second)
		var inboxCount int
		for time.Now().Before(deadline) {
			if err := db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureInboxCountSQL, userID).Scan(&inboxCount); err == nil && inboxCount >= baseline+3 {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		worker.Close()
		if inboxCount != baseline+3 {
			t.Fatalf("Outbox 到 Kafka 消费未完成：inbox=%d 预期=%d", inboxCount, baseline+3)
		}
		if restart == 0 {
			// 首个消费进程退出前模拟位点未提交：由第二个全新消费组从头重读原 Kafka 记录，验证 Inbox 和业务键防重。
			group = group + "-replay"
			cfg.Business.Consumers.MembershipGrowth.GroupID = group
			// 先将位点回退逻辑留给新消费组的起始位置（业务 worker 默认 AtStart 重读未消费位点）。
		}
	}
	after, err := repo.HGProfile(ctx, userID)
	// 三次真实投递前已经有两笔点赞（日上限 5 EXP、5 次），第三条已达日上限，实际奖励只能是 2 EXP，且不能超额。
	// 精确核对新增流水求和，避免日上限造成固定 +3 的错误假设。
	var netDelta int
	if err := db.QueryRowContext(ctx, q.HGMembershipKafkaFixtureLedgerSumSQL, userID, "video-"+suffix+"-%").Scan(&netDelta); err != nil {
		t.Fatal(err)
	}
	if err != nil || after.Experience-before.Experience != uint64(netDelta) || netDelta < 0 || netDelta > 3 {
		t.Fatalf("Outbox 投递新增流水与快照不一致：before=%d after=%d netDelta=%d err=%v", before.Experience, after.Experience, netDelta, err)
	}
}
