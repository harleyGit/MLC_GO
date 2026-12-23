package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"MLC_GO/internal/consumer"
	"MLC_GO/internal/events"
	runtime "MLC_GO/internal/infrastructure/kafka"
	"MLC_GO/internal/modules/iam"
	"MLC_GO/internal/modules/im/transport"
	"MLC_GO/internal/modules/notification"
	"MLC_GO/internal/modules/trade"
	hgkafka "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"

	"github.com/gorilla/websocket"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type hgSimProjectionProbe func(context.Context, events.EventEnvelope) error

func (probe hgSimProjectionProbe) Handle(ctx context.Context, envelope events.EventEnvelope) error {
	return probe(ctx, envelope)
}

func TestHGSimProjectionKafkaMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_KAFKA_ADDR")
	if address == "" {
		t.Skip("未提供独占 Kafka 地址")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "9092" || port == "19092" ||
		port == "29092" || port == "39092" || hgkafka.HGClient() != nil {
		t.Fatal("投影验证需要独占 Kafka")
	}
	store := hgSimTestStore(t, db, ctx)
	product, sku, _, seller := hgSimFixtureCatalog(t, ctx, db, 2)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	older := hgSimProjectionPayloads(t, ctx, db, order.OrderID)[0]
	noticeRepo := notification.HGNewRepository(db)
	hints := notification.HGNewHints()
	gateway, wsURL := hgSimProjectionGateway(t)
	if gateway != nil {
		hints.HGUsePublisher(gateway)
	}
	projector := &HGSimProjection{store: store, iam: iam.NewHGService(iam.NewHGRepository(db)),
		notices: notification.HGNewService(noticeRepo, hints)}

	topic := util.GenerateBusinessID("sim-projection")
	cfg := hgkafka.HGClusterConfig{Brokers: []string{address}, Topics: []string{topic}, Acks: hgkafka.HGAcksAll,
		Consumers: hgkafka.HGConsumerGroupConfigs{CommerceSimulation: hgkafka.HGConsumerConfig{Enabled: true, GroupID: topic}}}
	if err := hgkafka.HGInitKafka(hgkafka.HGKafkaClusterConfig{Business: cfg}); err != nil {
		t.Fatal(err)
	}
	defer hgkafka.HGCloseKafka()
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}}
	response, err := create.RequestWith(ctx, hgkafka.HGClient())
	if err != nil || len(response.Topics) != 1 || response.Topics[0].ErrorCode != 0 {
		t.Fatalf("创建隔离测试主题失败：%v", err)
	}
	send := func(id string, raw []byte) {
		t.Helper()
		if err := hgkafka.HGClient().ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(id), Value: raw}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	start := func(handler consumer.Handler) *runtime.HGRuntime {
		t.Helper()
		worker, err := runtime.NewRuntime(ctx, cfg, runtime.RuntimeDependencies{CommerceSimulation: handler})
		if err != nil {
			t.Fatal(err)
		}
		worker.Start()
		return worker
	}
	// 先切断本次 Kafka 客户端的连接，再向同一独占 broker 发送已提交的原始事件。
	disconnected, err := kgo.NewClient(kgo.SeedBrokers(address), kgo.RecordRetries(0),
		kgo.Dialer(func(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }))
	if err != nil {
		t.Fatal(err)
	}
	broken, stopBroken := context.WithTimeout(ctx, time.Second)
	sendErr := disconnected.ProduceSync(broken, &kgo.Record{Topic: topic, Key: []byte(order.OrderID), Value: older}).FirstErr()
	stopBroken()
	disconnected.Close()
	if sendErr == nil || !bytes.Equal(hgSimProjectionPayloads(t, ctx, db, order.OrderID)[0], older) {
		t.Fatal("Kafka 传输故障必须保留同一已提交的 Outbox 事件")
	}
	send(order.OrderID, older) // 新组在待消费事件发布后启动。
	down, err := sql.Open("mysql", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = down.Close(); err != nil {
		t.Fatal(err)
	}
	failing := *projector
	failing.store = &HGSimTradeStore{db: down}
	failed := make(chan error, 1)
	first := start(hgSimProjectionProbe(func(ctx context.Context, event events.EventEnvelope) error {
		err := failing.Handle(ctx, event)
		select {
		case failed <- err:
		default:
		}
		return err
	}))
	defer first.Close()
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("MySQL 连接池不可用却处理成功")
		}
	case <-ctx.Done():
		t.Fatal("新消费组未读到启动前的事件")
	}
	first.Close()
	if offset := hgSimProjectionOffset(t, ctx, topic); offset >= 0 {
		t.Fatalf("MySQL 写入前错误不能提交位点：%d", offset)
	}

	var socket *websocket.Conn
	if gateway != nil {
		socket = hgSimProjectionSocket(t, gateway, wsURL, buyer)
		defer socket.Close()
		other := hgSimProjectionSocket(t, gateway, wsURL, seller)
		defer other.Close()
	}
	online := start(projector)
	defer online.Close()
	hgSimAwaitOffset(t, ctx, topic, 1)
	if socket != nil {
		var signal struct {
			Push struct {
				Channel string `json:"channel"` // 已由网关限定为当前用户的私有频道。
				Pub     struct {
					Data map[string]string `json:"data"` // 仅事件类型与分类，不能带订单或收件信息。
				} `json:"pub"`
			} `json:"push"`
		}
		if err := socket.ReadJSON(&signal); err != nil || signal.Push.Channel != transport.HGBusinessChannel(buyer) ||
			len(signal.Push.Pub.Data) != 2 || signal.Push.Pub.Data["event_type"] != "notification.inbox.updated.v1" ||
			signal.Push.Pub.Data["category"] != "trade" {
			t.Fatalf("Centrifugo 未发布本人无正文交易提示：%v", err)
		}
		_ = socket.Close()
	}
	online.Close()
	// 断线期间让同组的新 worker 接管，此时发布较新的取消和一条早期版本的未读投影。
	if _, err := store.HGCancelSimOrder(ctx, buyer, order.OrderID); err != nil {
		t.Fatal(err)
	}
	otherOrder := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	if _, err := store.HGCancelSimOrder(ctx, buyer, otherOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	newer := hgSimProjectionPayloads(t, ctx, db, order.OrderID)
	outOfOrder := hgSimProjectionPayloads(t, ctx, db, otherOrder.OrderID)
	replayStart := time.Now()
	send(order.OrderID, newer[1])
	for _, raw := range [][]byte{outOfOrder[1], outOfOrder[0], outOfOrder[0]} {
		send(otherOrder.OrderID, raw)
	}
	end := hgSimProjectionEndOffset(t, ctx, topic)
	behind := end - hgSimProjectionOffset(t, ctx, topic)
	if end != 5 || behind != 4 {
		t.Fatalf("接管前应有四条实际积压：末位点=%d lag=%d", end, behind)
	}
	var handled atomic.Int32
	restarted := start(hgSimProjectionProbe(func(ctx context.Context, envelope events.EventEnvelope) error {
		handled.Add(1)
		return projector.Handle(ctx, envelope)
	}))
	defer restarted.Close()
	hgSimAwaitOffset(t, ctx, topic, end)
	t.Logf("Kafka 单分区接管：提交位点 1→%d，lag %d→0，发布至提交耗时 %s", end, behind, time.Since(replayStart).Round(time.Millisecond))
	if count := handled.Load(); count != 4 {
		t.Fatalf("接管后应从已提交位点续读四条，实际=%d", count)
	}
	var version uint64
	var state trade.HGTradeState
	if err = db.QueryRowContext(ctx, q.HGSimFixtureProjectionSQL, otherOrder.OrderID).Scan(&version, &state); err != nil || version != 2 || state != trade.HGSimClosed {
		t.Fatalf("乱序导致投影回退：%d %s %v", version, state, err)
	}
	if gateway != nil {
		reconnected := hgSimProjectionSocket(t, gateway, wsURL, buyer)
		defer reconnected.Close()
		t.Log("真实私有频道收到无正文提示；断线期间的事件由通知仓储补拉")
	}
	notices, _, err := noticeRepo.HGPage(ctx, buyer, "trade", ^uint64(0), 20, false)
	if err != nil || len(notices) != 4 {
		t.Fatalf("重复通知或丢通知：%d %v", len(notices), err)
	}
	view, err := store.HGSimOrder(ctx, buyer, order.OrderID)
	if err != nil || view.Version != 2 || view.Status != trade.HGSimClosed {
		t.Fatalf("断线后未从主库读到取消终态：%v", err)
	}
	notices, _, err = noticeRepo.HGPage(ctx, seller, "trade", ^uint64(0), 20, false)
	if err != nil || len(notices) != 0 {
		t.Fatalf("店铺不能看到未付款的交易消息：%d %v", len(notices), err)
	}
}

func hgSimProjectionEndOffset(t *testing.T, ctx context.Context, topic string) int64 {
	t.Helper()
	request := kmsg.NewPtrListOffsetsRequest()
	request.ReplicaID = -1
	request.Topics = []kmsg.ListOffsetsRequestTopic{{Topic: topic, Partitions: []kmsg.ListOffsetsRequestTopicPartition{
		{Partition: 0, Timestamp: -1}, // Kafka 约定 -1 查询末位点。
	}}}
	result, err := request.RequestWith(ctx, hgkafka.HGClient())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Topics) != 1 || len(result.Topics[0].Partitions) != 1 || result.Topics[0].Partitions[0].ErrorCode != 0 {
		t.Fatal("无法读取隔离测试分区末位点")
	}
	return result.Topics[0].Partitions[0].Offset
}

func hgSimProjectionPayloads(t *testing.T, ctx context.Context, db *sql.DB, orderID string) [][]byte {
	t.Helper()
	rows, err := db.QueryContext(ctx, q.HGSimFixtureOrderPayloadsSQL, orderID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var payloads [][]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		payloads = append(payloads, raw)
	}
	if err = rows.Err(); err != nil || len(payloads) < 1 || len(payloads) > 2 {
		t.Fatalf("测试订单已提交事件数量异常：%d %v", len(payloads), err)
	}
	return payloads
}

func hgSimProjectionOffset(t *testing.T, ctx context.Context, topic string) int64 {
	t.Helper()
	req := kmsg.NewPtrOffsetFetchRequest()
	req.Group = topic
	req.Topics = []kmsg.OffsetFetchRequestTopic{{Topic: topic, Partitions: []int32{0}}}
	response, err := req.RequestWith(ctx, hgkafka.HGClient())
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Groups) == 1 {
		group := response.Groups[0]
		if group.ErrorCode == 0 && len(group.Topics) == 1 && len(group.Topics[0].Partitions) == 1 &&
			group.Topics[0].Partitions[0].ErrorCode == 0 {
			return group.Topics[0].Partitions[0].Offset
		}
	}
	if response.ErrorCode == 0 && len(response.Topics) == 1 && len(response.Topics[0].Partitions) == 1 &&
		response.Topics[0].Partitions[0].ErrorCode == 0 {
		return response.Topics[0].Partitions[0].Offset
	}
	t.Fatalf("无法读取隔离 Kafka 消费位点，错误码=%d", response.ErrorCode)
	return -1
}

func hgSimAwaitOffset(t *testing.T, ctx context.Context, topic string, expected int64) {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for actual := hgSimProjectionOffset(t, ctx, topic); actual != expected; actual = hgSimProjectionOffset(t, ctx, topic) {
		if actual > expected {
			t.Fatalf("真实位点越过预期：%d > %d", actual, expected)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("位点未推进至 %d：%v", expected, ctx.Err())
		case <-ticker.C:
		}
	}
}

func hgSimProjectionGateway(t *testing.T) (*transport.HGCentrifugo, string) {
	t.Helper()
	address := os.Getenv("MLC_COMMERCE_TEST_CENTRIFUGO_ADDR")
	if address == "" {
		t.Log("未指定隔离 Centrifugo，本次只验证 Kafka 与通知持久化")
		return nil, ""
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "8000" {
		t.Fatal("实时验收需使用本机独占网关")
	}
	gateway, err := transport.HGNewCentrifugo("http://"+address, os.Getenv("CENTRIFUGO_HTTP_API_KEY"), os.Getenv("CENTRIFUGO_CLIENT_TOKEN_HMAC_SECRET_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gateway.HGClose)
	return gateway, "ws://" + address + "/connection/websocket"
}

func hgSimProjectionSocket(t *testing.T, gateway *transport.HGCentrifugo, endpoint, user string) *websocket.Conn {
	t.Helper()
	token, err := gateway.HGUserToken(user)
	if err != nil {
		t.Fatal(err)
	}
	socket, _, err := (&websocket.Dialer{HandshakeTimeout: 3 * time.Second}).Dial(endpoint, nil)
	if err != nil {
		t.Fatal("隔离 Centrifugo WebSocket 未就绪")
	}
	t.Cleanup(func() { _ = socket.Close() })
	_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = socket.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := socket.WriteJSON(map[string]any{"id": 1, "connect": map[string]string{"token": token}}); err != nil {
		t.Fatal("网关连接命令失败")
	}
	var reply struct {
		Connect struct {
			Subs map[string]json.RawMessage `json:"subs"` // 仅应订阅当前签名主体的本人频道。
		} `json:"connect"`
	}
	if err := socket.ReadJSON(&reply); err != nil || len(reply.Connect.Subs) != 1 || reply.Connect.Subs[transport.HGBusinessChannel(user)] == nil {
		t.Fatalf("网关未订阅唯一的本人频道：%v", err)
	}
	return socket
}
