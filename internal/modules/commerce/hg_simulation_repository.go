package commerce

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"MLC_GO/internal/events"
	event "MLC_GO/internal/events/order"
	"MLC_GO/internal/modules/commerce/payment"
	"MLC_GO/internal/modules/iam"
	hgmemberrepo "MLC_GO/internal/modules/membership/repository"
	memberhgsvc "MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/modules/trade"
	"MLC_GO/internal/outbox"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"

	"github.com/go-sql-driver/mysql"
	"github.com/spf13/viper"
)

// HGSimTradeStore 编排独占 MySQL 上的人民币虚拟卡交易，复用既有库存和 Outbox。
type HGSimTradeStore struct {
	db                   *sql.DB                            // 已验证部署登记的同实例主库，仅经事务写权威事实。
	outbox               *outbox.Repository                 // 复用事务 Outbox，topic 由隔离部署装配。
	acceptNew            bool                               // 启动期接收新承诺开关；维护模式仍处理已有交易。
	membershipGrowth     bool                               // 显式 debug 会员开启后为新完成订单登记成长事实。
	membershipGrowthRepo *hgmemberrepo.HGRepository         // 与模拟交易共享数据库池的成长写入器。
	membershipZone       *time.Location                     // 签到及订单奖励业务日时区。
	membershipSub        *memberhgsvc.HGSubscriptionService // 付费会员卡开通与撤销服务，未开启时为 nil。
	channels             payment.HGRegistry                 // 当前部署的只读收银台能力，查询与发起支付共用。
	pin                  *hgSimPINSecurity                  // 启动时装配的 PIN、IAM 和限流，缺失时拒绝授权。
	addressBox           cipher.AEAD                        // 加密服务端已核对的订单地址和配送备注。
	addressKey           []byte                             // 对报价中的地址身份做带密钥校验；不写入数据库。
	pickup               hgSimPickupAdapter                 // 已装配的模拟预约适配器，事务外调用。
	logisticsKey         []byte                             // 可选的独立物流验签密钥；缺失时拒绝渠道回调。
	shopIAM              *iam.HGService                     // 现有 IAM 权威，用于计算店主可执行权限。
	receiptAfter         time.Duration                      // 可信签收后自动确认时长，部署默认七天。
	settlementDelay      time.Duration                      // 确认收货到允许店铺结算的最短时长，默认零。
	reconcileMetrics     [4]hgSimAuditMetric                // 每个固定范围的对账采样，不在 Prometheus 抓取时读库。
}

const hgSimSchemaVersion = 131 // 装配模拟入口及资金异常冻结所需的数据版本。

// HGNewSimTradeStore 在独立声明、迁移与本库部署登记均有效时构建服务。
// 默认启动返回 nil；显式隔离部署登记不符返回错误，不注册面向用户的入口。
func HGNewSimTradeStore(ctx context.Context, db *sql.DB, topic string, cfg config.HGTradeSimulationConfig) (*HGSimTradeStore, error) {
	if !cfg.Isolated() {
		return nil, nil
	}
	if cfg.Environment != config.EnvDebug || db == nil || topic == "" {
		return nil, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	var version uint64
	var dirty bool
	if err := db.QueryRowContext(ctx, q.HGGetCrawlerMigrationVersionSQL).Scan(&version, &dirty); err != nil || dirty || version < hgSimSchemaVersion {
		return nil, errors.New("模拟交易库迁移版本不足或处于 dirty 状态")
	}
	var found int
	if err := db.QueryRowContext(ctx, q.HGSimDeploymentSQL, cfg.DeploymentID, cfg.Environment).Scan(&found); err != nil || found != 1 {
		return nil, errors.New("目标库未登记当前隔离模拟部署及阶段")
	}
	var utc bool
	if err := db.QueryRowContext(ctx, q.HGSimUTCConfigSQL).Scan(&utc); err != nil || !utc {
		return nil, errors.New("模拟交易要求 MySQL 连接时区显式配置为 UTC")
	}
	var registry payment.HGRegistry
	if viper.IsSet("payment_channels") {
		var channels []payment.HGChannelConfig
		if err := viper.UnmarshalKey("payment_channels", &channels); err != nil {
			return nil, errors.New("收银台渠道配置无法解析")
		}
		var err error
		if registry, err = payment.HGNewRegistry(channels); err != nil {
			return nil, err
		}
	}
	return &HGSimTradeStore{db: db, outbox: outbox.NewRepository(db, topic), acceptNew: cfg.AcceptNew, channels: registry, pickup: hgSimDemoPickup{},
		shopIAM: iam.NewHGService(iam.NewHGRepository(db)), receiptAfter: 7 * 24 * time.Hour}, nil
}

// hgTransact 仅对已确认回滚的死锁/锁超时重试整个短事务；提交错误原样返回供权威查询确认。
// 操作内仅访问本事务 MySQL，不得做网络 I/O、生成不可重放的外部影响或执行密码 KDF。
func (s *HGSimTradeStore) hgTransact(ctx context.Context, operation func(*sql.Tx) error) error {
	for attempt := 0; ; attempt++ {
		retry, err := s.hgTransactOnce(ctx, operation)
		if !retry || attempt >= 2 {
			return err
		}
		timer := time.NewTimer(time.Duration(1<<attempt) * 15 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *HGSimTradeStore) hgTransactOnce(ctx context.Context, operation func(*sql.Tx) error) (bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = operation(tx); err != nil {
		rollback := tx.Rollback()
		var dbErr *mysql.MySQLError
		retry := rollback == nil && errors.As(err, &dbErr) && (dbErr.Number == 1205 || dbErr.Number == 1213)
		return retry, err
	}
	return false, tx.Commit()
}

// HGConfigureMembershipGrowth 装配同库成长写入器；迁移或业务时区不完整时启动失败，避免运行期回滚交易。
func (s *HGSimTradeStore) HGConfigureMembershipGrowth(enabled bool, topic string) error {
	s.membershipGrowth = false
	s.membershipGrowthRepo, s.membershipZone = nil, nil
	if !enabled {
		return nil
	}
	zone, err := config.HGMembershipZone()
	if err != nil {
		return err
	}
	if err := hgmemberrepo.HGCheckSchemaVersion(context.Background(), s.db); err != nil {
		return err
	}
	s.membershipZone = zone
	s.membershipGrowthRepo = hgmemberrepo.HGNewRepository(s.db, topic)
	s.membershipGrowth = true
	return nil
}

// hgSimCommand 只绑定持久化的非敏感语义，不接收 PIN、OTP 或含密码的 DTO。
type hgSimCommand struct {
	actor     string   // 可信 JWT 或内部服务主体。
	operation string   // ASCII 稳定命令类别，最长 32 字符。
	key       string   // 原始请求 ID，始终在主体及操作作用域内使用。
	hash      [32]byte // 仅由非敏感字段组成的规范摘要。
}

func hgSimHash(parts ...string) [32]byte {
	payload, _ := json.Marshal(parts) // 字符串数组的 JSON 编码保留字段边界。
	return sha256.Sum256(payload)
}

func hgSimReplayCommand(ctx context.Context, db hgTemplateQuerier, command hgSimCommand) (string, bool, error) {
	var previous []byte
	var resource string
	err := db.QueryRowContext(ctx, q.HGSimCommandReadSQL, command.actor, command.operation, command.key).Scan(&previous, &resource)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !bytes.Equal(command.hash[:], previous) {
		return "", false, hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
	}
	return resource, true, nil
}

func hgSimSaveCommand(ctx context.Context, tx *sql.Tx, command hgSimCommand, resource string) error {
	_, err := tx.ExecContext(ctx, q.HGSimCommandInsertSQL, command.actor, command.operation, command.key, command.hash[:], resource)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
	}
	return err
}

func hgSimClaimInbox(ctx context.Context, tx *sql.Tx, consumer, eventID string) (bool, error) {
	_, err := tx.ExecContext(ctx, q.HGSimInboxInsertSQL, consumer, eventID)
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) && dbErr.Number == 1062 {
		return false, nil
	}
	return err == nil, err
}

// hgSimChange 为一次已授权变更提供稳定审计和最小事件载荷。
type hgSimChange struct {
	order    string             // 权威订单业务 ID。
	version  uint64             // 此次提交后的正整数聚合版本。
	action   string             // 服务端定义的审计动作和事件类型。
	actor    string             // JWT 或任务身份，不接收客户端声称的用户。
	request  string             // 命令请求标识，用于审计和因果关联。
	from, to trade.HGTradeState // 变更前后主状态；由已锁定的业务事实计算。
}

func (s *HGSimTradeStore) hgRecordChange(ctx context.Context, tx *sql.Tx, change hgSimChange) error {
	meta := events.NewEventMeta(ctx)
	meta.RequestID = change.request
	if _, err := tx.ExecContext(ctx, q.HGSimStateLogInsertSQL, change.order, change.version, change.action,
		change.actor, change.request, meta.TraceID, change.from, change.to); err != nil {
		return err
	}
	return s.outbox.SaveTx(ctx, tx, event.HGSimTradeChanged{
		EventMeta: meta, OrderID: change.order, OrderVersion: change.version, Kind: change.action,
	})
}
