package commerce

import (
	consumer "MLC_GO/internal/consumer/commerce_catalog"
	"MLC_GO/internal/events"
	commerceevents "MLC_GO/internal/events/commerce"
	"MLC_GO/internal/infrastructure/eventbus"
	kafkaruntime "MLC_GO/internal/infrastructure/kafka"
	"MLC_GO/internal/outbox"
	config "MLC_GO/internal/pkg/config"
	hgkafka "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestHGGovernanceOutboxInboxMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 102)
	actor, id := util.GenerateBusinessID("GOV_ACTOR"), util.GenerateBusinessID("GOV_CAT")
	topic := "mlc.commerce.isolated.attribute-" + strings.ToLower(util.GenerateULID())
	repo := HGNewRepository(db).HGWithCatalogOutbox(topic)
	s := HGNewService(repo, hgCommerceTestReviewer{})
	key := hgGovernanceInboxKey("commerce_category", id)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, op := range []struct {
			query string // 带当次随机 ID 的清理语句。
			args  []any  // 只指定本次会话的临时夹具。
		}{
			{q.HGCommerceFixtureRemoveInboxSQL, []any{key}}, {q.HGCommerceFixtureRemoveGovernanceOutboxSQL, []any{id, topic}},
			{q.HGCommerceFixtureRemoveAdminAuditSQL, []any{actor, id}}, {q.HGCommerceFixtureRemoveCategorySQL, []any{id}},
		} {
			if _, err := db.ExecContext(clean, op.query, op.args...); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := s.HGCreateCategory(ctx, actor, HGCategoryRequest{CategoryID: id, Name: "治理事件隔离类目"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HGEditCategory(ctx, actor, id, HGCategoryEditRequest{CategoryID: id, Name: "修改后的隔离类目"}); err != nil {
		t.Fatal(err)
	}
	if err := s.HGDeleteCategory(ctx, actor, HGCategoryDeleteRequest{CategoryID: id}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, q.HGCommerceFixtureGovernanceOutboxSQL, id, topic)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var envelopes []events.EventEnvelope
	for rows.Next() {
		var raw []byte
		var envelope events.EventEnvelope
		if err = rows.Scan(&raw); err != nil || json.Unmarshal(raw, &envelope) != nil {
			t.Fatalf("读取持久化治理信封失败：%v", err)
		}
		envelopes = append(envelopes, envelope)
	}
	if err = rows.Err(); err != nil || len(envelopes) != 3 || envelopes[2].EventName != commerceevents.HGCategoryDisabledEvent {
		t.Fatalf("治理事务应写三条 Outbox：%d %v", len(envelopes), err)
	}
	var event commerceevents.HGGovernanceEvent
	if err = json.Unmarshal(envelopes[2].Payload, &event); err != nil {
		t.Fatal(err)
	}
	if broker := os.Getenv("MLC_COMMERCE_TEST_KAFKA_ADDR"); broker != "" {
		hgTestGovernanceBroker(t, ctx, db, repo, broker, topic, event, envelopes[2].EventID)
	}
	h := consumer.HGNewConsumer(repo)
	for _, i := range []int{2, 0, 1, 2} {
		if err = h.Handle(ctx, envelopes[i]); err != nil {
			t.Fatal(err)
		}
	}
	var last uint64
	var lastEvent string
	if err = db.QueryRowContext(ctx, q.HGCommerceInboxReadSQL, key).Scan(&last, &lastEvent); err != nil ||
		last != event.AuditID || lastEvent != envelopes[2].EventID {
		t.Fatalf("重复及乱序不能回退治理水位：%d %v", last, err)
	}
	event.EntityID = util.GenerateBusinessID("MISSING_GOV")
	missing, err := events.NewEnvelope(event)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Handle(ctx, missing); !hgkafka.HGIsTerminalError(err) || !errors.Is(err, commerceevents.ErrHGMissingGovernanceAudit) {
		t.Fatalf("未提交的审计事实不可推进水位：%v", err)
	}
}

// hgTestGovernanceBroker 只在独占 MySQL 和一次性 Kafka 上验证真实投递；标准用例不创建主题或启动 dispatcher。
func hgTestGovernanceBroker(t *testing.T, ctx context.Context, db *sql.DB, repo *HGRepository, broker, topic string, event commerceevents.HGGovernanceEvent, eventID string) {
	t.Helper()
	host, port, err := net.SplitHostPort(broker)
	switch port {
	case "", "9092", "19092", "29092", "39092":
		t.Fatal("禁止使用常用 Kafka 端口")
	}
	mysqlCfg, cfgErr := config.GetMySQLConfig()
	if err != nil || cfgErr != nil || host != "127.0.0.1" || mysqlCfg.Host != "127.0.0.1" || mysqlCfg.Port == "3306" ||
		os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR") == "" || hgkafka.HGClient() != nil {
		t.Fatal("需要独占的本机 Kafka 和非默认 MySQL 配置")
	}
	dispatcher := outbox.NewDispatcher(outbox.NewRepository(db, topic), eventbus.KafkaByteProducer{})
	dispatch := func() {
		t.Helper()
		var other bool
		if err := db.QueryRowContext(ctx, q.HGCommerceFixtureOtherPendingOutboxSQL, event.EntityID, topic).Scan(&other); err != nil || other {
			t.Fatalf("隔离库仍存在其他消息，停止认领：%v", err)
		}
		if err := dispatcher.DispatchOnce(ctx, 3); err != nil {
			t.Fatal(err)
		}
	}
	stateCount := func(status string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q.HGCommerceFixtureGovernanceOutboxStateSQL, event.EntityID, topic, status, 1).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	dispatch() // 故障阶段故意未装配 producer；事务已提交，只更新 Outbox 重试状态。
	if stateCount("pending") != 3 {
		t.Fatal("投递故障没有保留三条待重试消息")
	}
	cfg := hgkafka.HGClusterConfig{Brokers: []string{broker}, Topics: []string{topic}, Acks: hgkafka.HGAcksAll,
		Consumers: hgkafka.HGConsumerGroupConfigs{CommerceCatalog: hgkafka.HGConsumerConfig{Enabled: true, GroupID: topic}}}
	if err := hgkafka.HGInitKafka(hgkafka.HGKafkaClusterConfig{Business: cfg}); err != nil {
		t.Fatal(err)
	}
	defer hgkafka.HGCloseKafka()
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}}
	response, err := create.RequestWith(ctx, hgkafka.HGClient())
	if err != nil || len(response.Topics) != 1 || response.Topics[0].ErrorCode != 0 {
		t.Fatalf("新建隔离测试主题失败：%v", err)
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	wait := func(done func() bool) {
		t.Helper()
		for !done() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatal("隔离 Kafka 验收未在预算内完成")
			}
		}
	}
	wait(func() bool { dispatch(); return stateCount("published") == 3 })
	runtime, err := kafkaruntime.NewRuntime(ctx, cfg, kafkaruntime.RuntimeDependencies{CommerceCatalog: repo})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.Start()
	key := hgGovernanceInboxKey(commerceevents.HGGovernanceTarget(event.Action), event.EntityID)
	wait(func() bool {
		var version uint64
		var inbound string
		err := db.QueryRowContext(ctx, q.HGCommerceInboxReadSQL, key).Scan(&version, &inbound)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
		return version == event.AuditID && inbound == eventID
	})
	t.Log("三条 Outbox 消息在 producer 不可用时保留；装配真实单节点 Kafka 后均投递，新消费组从头恢复 Inbox。")
}

func TestHGPublishedTemplateCacheRedisMySQL(t *testing.T) {
	db, ctx := hgCommerceLocalDB(t, 102)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("未提供隔离 Redis 地址")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "6379" {
		t.Fatal("只允许本机隔离 Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: address, DB: 9, MaxRetries: -1, DialTimeout: 50 * time.Millisecond, ReadTimeout: 50 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	repo := HGNewRepository(db)
	s := HGNewService(repo, hgCommerceTestReviewer{}).HGWithCatalogCache(hgredis.HGNewRedisServiceWithClient(client))
	id, actor := util.GenerateBusinessID("CACHE_CAT"), util.GenerateBusinessID("CACHE_ADMIN")
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, query := range []string{q.HGCommerceFixtureRemoveTemplateSQL, q.HGCommerceFixtureRemoveCategorySQL} {
			if _, err := db.ExecContext(clean, query, id); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.ExecContext(clean, q.HGCommerceFixtureRemoveAdminAuditSQL, actor, id); err != nil {
			t.Error(err)
		}
	})
	if _, err = s.HGCreateCategory(ctx, actor, HGCategoryRequest{CategoryID: id, Name: "Redis 模板隔离类目"}); err != nil {
		t.Fatal(err)
	}
	save := HGTemplateWrite{CategoryID: id, ProductType: HGPhysical, ExpectedVersion: 1,
		Rules: &HGCategoryRules{Bindings: []HGTemplateBinding{{Rule: HGAttributeDefinition{ID: "color", Kind: "sale", Filterable: true, MaxValues: 3},
			OptionPolicy: "whitelist", OptionIDs: []string{"black", "white"}}}}}
	publish := func() uint32 {
		t.Helper()
		draft, err := s.HGWriteTemplate(ctx, actor, save, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.HGWriteTemplate(ctx, actor, HGTemplateWrite{CategoryID: id, ProductType: HGPhysical, ExpectedVersion: draft.Version}, true); err != nil {
			t.Fatal(err)
		}
		return draft.Version
	}
	v1 := publish()
	initial, err := s.hgReadCachedTemplate(ctx, id, HGPhysical, 0)
	if err != nil || initial.Version != v1 || len(initial.Attributes) != 1 || len(initial.Attributes[0].Options) != 2 {
		t.Fatalf("模板初次回源失败：%+v %v", initial, err)
	}
	cacheKey := func(version uint32) string {
		t.Helper()
		var selected uint32
		var published time.Time
		if err := db.QueryRowContext(ctx, q.HGCommerceTemplatePinnedPointerSQL, id, HGPhysical, version).Scan(&selected, &published); err != nil {
			t.Fatal(err)
		}
		key := hgredis.HGCommerceTemplateKey(id, HGPhysical, selected, published.UnixMilli())
		t.Cleanup(func() {
			clean, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			if err := client.Del(clean, key).Err(); err != nil {
				t.Error(err)
			}
		})
		return key
	}
	if ttl, err := client.TTL(ctx, cacheKey(v1)).Result(); err != nil || ttl < 3*time.Hour || ttl > 4*time.Hour+3*time.Minute {
		t.Fatalf("已发布版本应进入 Redis 且具有 TTL：%s %v", ttl, err)
	}
	save.ExpectedVersion = v1
	save.Rules.Bindings[0].OptionIDs = []string{"blue"}
	v2 := publish()
	current, err := s.hgReadCachedTemplate(ctx, id, HGPhysical, 0)
	if err != nil || current.Version != v2 || len(current.Attributes) != 1 || len(current.Attributes[0].Options) != 1 || current.Attributes[0].Options[0].ID != "blue" {
		t.Fatalf("新模板不能命中旧版本：%+v %v", current, err)
	}
	cacheKey(v2)

	// 独立连接吞住 Redis 握手，不暂停任何实际服务器，也不把共享客户端的秒级超时降到测试值。
	conn, stalled := net.Pipe()
	defer stalled.Close()
	blocked := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		Dialer: func(context.Context, string, string) (net.Conn, error) { return conn, nil }})
	defer blocked.Close()
	s.HGWithCatalogCache(hgredis.HGNewRedisServiceWithClient(blocked))
	started := time.Now()
	history, err := s.hgReadCachedTemplate(ctx, id, HGPhysical, v1)
	elapsed := time.Since(started)
	if err != nil || history.Version != v1 || len(history.Attributes) != 1 || len(history.Attributes[0].Options) != 2 || elapsed > 500*time.Millisecond {
		t.Fatalf("Redis 不响应时须及时回源历史快照：%s %+v %v", elapsed, history, err)
	}
	t.Logf("单次 Redis 连接无响应后回源 MySQL：%s", elapsed)
}
