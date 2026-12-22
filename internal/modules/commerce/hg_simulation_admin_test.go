package commerce

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/events"
	"MLC_GO/internal/modules/iam"
	"MLC_GO/internal/modules/notification"
	user "MLC_GO/internal/modules/user/service"
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
)

func TestHGSimBankRequestBounds(t *testing.T) {
	input := hgSimBankRequest{Kind: "ADJUST", AccountID: "SAMPLE", Ticket: "TICKET", RequestID: "REQUEST", Reason: "测试"}
	for _, invalid := range []int64{0, -5000001, 5000001} {
		input.Value = invalid
		if err := hgSimValidateBankRequest(input); err == nil {
			t.Fatalf("接受越界调账：%d", invalid)
		}
	}
}

type hgSimBankFixtureActor struct {
	id       string // 隔离生成的真正 IAM 管理员用户 ID。
	password string // 测试期间供 IAM 复核的临时密码。
	factor   []byte // 仅内存保存的临时 OTP 密钥。
}

// hgSimFixtureCode 按标准 TOTP 客户端协议为测试主体生成当前时间步的验证码。
func hgSimFixtureCode(factor []byte, counter int64) string {
	var payload [8]byte
	binary.BigEndian.PutUint64(payload[:], uint64(counter))
	mac := hmac.New(sha1.New, factor)
	_, _ = mac.Write(payload[:])
	sum := mac.Sum(nil)
	offset := int(sum[len(sum)-1] & 15)
	number := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", number%1000000)
}

func hgSimFixtureBankActor(t *testing.T, ctx context.Context, db *sql.DB, authority *iam.HGService, role string) hgSimBankFixtureActor {
	t.Helper()
	actor := hgSimBankFixtureActor{id: util.GenerateBusinessID("SIMOPS"), password: util.GenerateBusinessID("FIXTURE")}
	salt := util.GenerateBusinessID("SALT")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureUserSQL, actor.id, actor.id, util.HashPassword(actor.password, salt), salt)
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureAdminSQL, actor.id, "BNK"+actor.id[len(actor.id)-8:])
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureAdminGrantSQL, actor.id, "sim-bank-fixture")
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureBankRoleBindSQL, actor.id, role)
	factor, _, err := authority.HGEnrollOwnMFA(ctx, actor.id, actor.password)
	if err != nil {
		t.Fatal(err)
	}
	actor.factor, err = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(factor)
	if err != nil {
		t.Fatal("MFA 临时密钥格式错误")
	}
	if err = authority.HGConfirmOwnMFA(ctx, actor.id, hgSimFixtureCode(actor.factor, time.Now().Unix()/30-1)); err != nil {
		t.Fatal(err)
	}
	return actor
}

func (actor hgSimBankFixtureActor) credentials() hgSimBankMFA {
	return hgSimBankMFA{Password: actor.password, MFACode: hgSimFixtureCode(actor.factor, time.Now().Unix()/30)}
}

func TestHGSimBankSeparateApprovalMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Skip("银行审批验收要求隔离 Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	ctx = user.HGContextWithSessionGeneration(ctx, 0)
	authority := iam.NewHGService(iam.NewHGRepository(db).WithHGPermissionCache(hgredis.HGNewRedisServiceWithClient(client)))
	store := hgSimTestStore(t, db, ctx)
	if err = store.HGConfigureSimPIN(client, authority, strings.Repeat("2a", 32)); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MLC_IAM_MFA_KEY_HEX", hex.EncodeToString(key))
	role := strings.ToLower(util.GenerateBusinessID("sim_bank_fixture"))
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureBankRoleSQL, role)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureBankRolePermissionsSQL, role)
	admin := func() hgSimBankFixtureActor {
		t.Helper()
		return hgSimFixtureBankActor(t, ctx, db, authority, role)
	}
	buyer := hgSimFixtureBuyer(t, ctx, db)
	card, err := store.HGActivateSimCard(ctx, buyer)
	if err != nil || card.BalanceMinor != 5000000 {
		t.Fatalf("默认开户初始额不正确：%v", err)
	}
	requester, approver := admin(), admin()
	readCard := func(owner string) hgSimOpsCard {
		t.Helper()
		found, err := store.hgSimBankCards(ctx, approver.id, owner, "", "")
		if err != nil || len(found.Items) != 1 {
			t.Fatalf("运营精确搜索失败：%v", err)
		}
		return found.Items[0]
	}
	current := readCard(buyer)
	if _, err = store.hgSimBankCards(ctx, buyer, buyer, "", ""); hgerrors.Resolve(err).Code != hgerrors.HGCommonForbidden {
		t.Fatalf("普通买家不能读取运营卡列表：%v", err)
	}
	request := func(actor hgSimBankFixtureActor, command hgSimBankRequest) hgSimBankApproval {
		t.Helper()
		command.Ticket, command.RequestID, command.Reason = util.GenerateBusinessID("TICKET"), util.GenerateBusinessID("REQ"), "隔离银行验收"
		command.hgSimBankMFA = actor.credentials()
		out, err := store.hgSimRequestBankApproval(ctx, actor.id, command)
		if err != nil || out.Status != "PENDING" {
			t.Fatalf("未创建银行申请：%v", err)
		}
		return out
	}
	approve := func(actor hgSimBankFixtureActor, record hgSimBankApproval, expected string) {
		t.Helper()
		decision := hgSimBankDecision{hgSimBankMFA: actor.credentials(), ApprovalID: record.ID, RequestID: util.GenerateBusinessID("DECIDE"), Decision: "approve"}
		out, err := store.hgSimDecideBankApproval(ctx, actor.id, decision)
		if err != nil || out.Status != expected {
			t.Fatalf("裁决 %s，期望 %s，原因：%v", out.Status, expected, err)
		}
		replay, err := store.hgSimDecideBankApproval(ctx, actor.id, decision)
		if err != nil || replay.Status != expected {
			t.Fatalf("原裁决幂等恢复失败：%v", err)
		}
		var audit int
		if err = db.QueryRowContext(ctx, q.HGSimFixtureBankAuditCountSQL, record.ID, expected).Scan(&audit); err != nil || audit != 1 {
			t.Fatalf("裁决未写唯一审计：%d %v", audit, err)
		}
	}
	freeze := true
	adjust := request(requester, hgSimBankRequest{Kind: "ADJUST", AccountID: current.Account, Value: 1000, Version: current.Version, ControlVersion: current.Control})
	stale := request(admin(), hgSimBankRequest{Kind: "FREEZE", AccountID: current.Account, Flag: &freeze, Version: current.Version, ControlVersion: current.Control})
	decision := hgSimBankDecision{hgSimBankMFA: requester.credentials(), ApprovalID: adjust.ID, RequestID: util.GenerateBusinessID("DECIDE"), Decision: "approve"}
	if _, err = store.hgSimDecideBankApproval(ctx, requester.id, decision); hgerrors.Resolve(err).Code != hgerrors.HGCommonForbidden {
		t.Fatalf("发起人可批准自己的申请：%v", err)
	}
	decision.hgSimBankMFA = approver.credentials()
	decision.MFACode = "abcdef"
	if _, err = store.hgSimDecideBankApproval(ctx, approver.id, decision); hgerrors.Resolve(err).Code != hgerrors.HGAuthMFACodeInvalid {
		t.Fatalf("不正确的 MFA 不能审批：%v", err)
	}
	approve(approver, adjust, "APPLIED")
	approve(admin(), stale, "STALE")
	current = readCard(buyer)
	if current.Balance != 5001000 || current.Frozen || current.Version != 2 {
		t.Fatalf("调账应只影响一次且过期版本无法冻结：%+v", current)
	}
	entries, err := store.hgSimBankOperatorEntries(ctx, approver.id, current.Account, "")
	if err != nil || len(entries.Items) != 2 || entries.Items[0].Kind != "ADJUST" || entries.Items[0].DeltaMinor != 1000 {
		t.Fatalf("调整流水不唯一或有不正确款项：%v", err)
	}
	var raw []byte
	if err = db.QueryRowContext(ctx, q.HGSimFixtureBankNoticeOutboxSQL, adjust.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var envelope events.EventEnvelope
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	inbox := notification.HGNewRepository(db)
	projector := &HGSimProjection{store: store, notices: notification.HGNewService(inbox)}
	for range 2 {
		if err = projector.Handle(ctx, envelope); err != nil {
			t.Fatal(err)
		}
	}
	notices, _, err := inbox.HGPage(ctx, buyer, "wallet", ^uint64(0), 5, false)
	if err != nil || len(notices) != 1 || notices[0].TargetType != "sim_bank" {
		t.Fatalf("卡主通知未按审批事件幂等入箱：%v", err)
	}
	toFreeze := request(admin(), hgSimBankRequest{Kind: "FREEZE", AccountID: current.Account, Flag: &freeze, Version: current.Version, ControlVersion: current.Control})
	approve(admin(), toFreeze, "APPLIED")
	frozen := readCard(buyer)
	if !frozen.Frozen || frozen.Version != current.Version || frozen.Control != current.Control+1 {
		t.Fatal("冻结不应插入账本分录或遗漏风控版本")
	}
	var policy hgSimBankPolicy
	if err = db.QueryRowContext(ctx, q.HGSimPolicyReadSQL).Scan(&policy.Version, &policy.Initial, &policy.Enabled); err != nil {
		t.Fatal(err)
	}
	enabled := true
	change := request(admin(), hgSimBankRequest{Kind: "POLICY", Value: 4000000, Flag: &enabled, Version: policy.Version})
	approve(admin(), change, "APPLIED")
	newBuyer := hgSimFixtureBuyer(t, ctx, db)
	newCard, err := store.HGActivateSimCard(ctx, newBuyer)
	if err != nil || newCard.BalanceMinor != 4000000 || newCard.Policy != policy.Version+1 || readCard(buyer).Balance != 5001000 {
		t.Fatalf("新开户策略影响了旧卡或没有应用：%v", err)
	}
	newAccount := readCard(newBuyer)
	reducer := admin()
	tooMuch := hgSimBankRequest{hgSimBankMFA: reducer.credentials(), Kind: "ADJUST", AccountID: newAccount.Account, Value: -5000000,
		Version: newAccount.Version, ControlVersion: newAccount.Control, Ticket: "NEGATIVE-TEST", RequestID: "NEGATIVE-TEST", Reason: "不能透支的测试"}
	if _, err = store.hgSimRequestBankApproval(ctx, reducer.id, tooMuch); hgerrors.Resolve(err).Code != hgerrors.HGPaymentBalanceInsufficient {
		t.Fatalf("减款超额可创建申请：%v", err)
	}
	restore := request(admin(), hgSimBankRequest{Kind: "POLICY", Value: policy.Initial, Flag: &policy.Enabled, Version: newCard.Policy})
	approve(admin(), restore, "APPLIED")
	expired := request(admin(), hgSimBankRequest{Kind: "ADJUST", AccountID: newAccount.Account, Value: 1, Version: newAccount.Version, ControlVersion: newAccount.Control})
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureBankApprovalExpireSQL, expired.ID)
	approve(admin(), expired, "STALE")
	if readCard(newBuyer).Balance != 4000000 {
		t.Fatal("过期申请或恢复新开户策略影响已有卡")
	}
}
