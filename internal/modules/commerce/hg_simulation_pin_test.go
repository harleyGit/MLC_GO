package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"net"
	"os"
	"testing"
	"time"

	rkeys "MLC_GO/internal/pkg/redis"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	goredis "github.com/redis/go-redis/v9"
)

func TestHGSimPINVerification(t *testing.T) {
	pin := &hgSimPINSecurity{pepper: bytes.Repeat([]byte{7}, 32)}
	salt, digest, err := pin.hgNewHash("314159")
	if err != nil || len(salt) != 16 || len(digest) != 32 {
		t.Fatal("PIN 凭证长度或生成失败", err)
	}
	credential := hgSimPINCredential{salt: salt, digest: digest, pepperVersion: 1}
	for _, tc := range []struct {
		input string
		match bool
	}{
		{"314159", true},
		{"314158", false},
		{"", false},
		{"１２３４５６", false},
	} {
		match, err := pin.hgVerify(tc.input, credential)
		if err != nil || match != tc.match {
			t.Fatalf("密码校验结果不符，match=%t，错误=%v", match, err)
		}
	}
}

func TestHGSimChallengeBinding(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	actor := hgSimActor{user: "BUYER", session: "SESSION"}
	payment := hgSimPaymentTarget{order: "ORDER", orderVersion: 2, amount: 599900, currency: "CNY", status: 1, expires: now.Add(time.Minute), now: now}
	pin := hgSimPINCredential{version: 5}
	challenge := hgSimChallenge{
		session: hgSimSessionDigest(actor.session), card: "CARD", amount: payment.amount,
		currency: payment.currency, orderVersion: payment.orderVersion, pinVersion: pin.version,
		expires: now.Add(30 * time.Second),
	}
	if err := challenge.hgValidate(actor, "CARD", payment, pin); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		alter func(*hgSimActor, *string, *hgSimPaymentTarget, *hgSimPINCredential, *hgSimChallenge)
	}{
		{"另一会话", func(a *hgSimActor, _ *string, _ *hgSimPaymentTarget, _ *hgSimPINCredential, _ *hgSimChallenge) {
			a.session = "OTHER"
		}},
		{"另一张卡", func(_ *hgSimActor, id *string, _ *hgSimPaymentTarget, _ *hgSimPINCredential, _ *hgSimChallenge) {
			*id = "OTHER"
		}},
		{"订单版本变化", func(_ *hgSimActor, _ *string, p *hgSimPaymentTarget, _ *hgSimPINCredential, _ *hgSimChallenge) {
			p.orderVersion++
		}},
		{"支付金额变化", func(_ *hgSimActor, _ *string, p *hgSimPaymentTarget, _ *hgSimPINCredential, _ *hgSimChallenge) {
			p.amount++
		}},
		{"PIN 重置", func(_ *hgSimActor, _ *string, _ *hgSimPaymentTarget, p *hgSimPINCredential, _ *hgSimChallenge) {
			p.version++
		}},
		{"挑战到期", func(_ *hgSimActor, _ *string, p *hgSimPaymentTarget, _ *hgSimPINCredential, c *hgSimChallenge) {
			p.now = c.expires
		}},
		{"挑战重放", func(_ *hgSimActor, _ *string, p *hgSimPaymentTarget, _ *hgSimPINCredential, c *hgSimChallenge) {
			c.used = sql.NullTime{Time: p.now, Valid: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, id, p, c, candidate := actor, "CARD", payment, pin, challenge
			tc.alter(&a, &id, &p, &c, &candidate)
			if got := hgerrors.Resolve(candidate.hgValidate(a, id, p, c)).Code; got != hgerrors.HGPaymentChallengeInvalid {
				t.Fatalf("应拒绝失效挑战，业务码=%d", got)
			}
		})
	}
}

func BenchmarkHGSimPINArgon2(b *testing.B) {
	pin := &hgSimPINSecurity{pepper: bytes.Repeat([]byte{7}, 32)}
	salt := bytes.Repeat([]byte{3}, 16)
	for range b.N {
		pin.hgDerive("314159", salt)
	}
}

func TestHGSimPINFailuresMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, 124)
	store := hgSimTestStore(t, db, ctx)
	owner := hgSimFixtureBuyer(t, ctx, db)
	if _, err := store.HGActivateSimCard(ctx, owner); err != nil {
		t.Fatal(err)
	}
	pin := &hgSimPINSecurity{pepper: bytes.Repeat([]byte{7}, 32)}
	salt, digest, err := pin.hgNewHash("314159")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, owner, salt, digest, false) }); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		var code hgerrors.Code
		err = store.hgTransact(ctx, func(tx *sql.Tx) error {
			credential, err := hgSimReadPIN(ctx, tx, owner, true)
			if err != nil {
				return err
			}
			code, err = hgSimApplyPINResult(ctx, tx, owner, credential, time.Now().UTC(), false)
			return err
		})
		if err != nil || (i < 5 && code != hgerrors.HGPaymentPINInvalid) || (i == 5 && code != hgerrors.HGPaymentPINLocked) {
			t.Fatalf("第 %d 次失败持久化结果错误：%v %v", i, code, err)
		}
	}
	credential, err := hgSimReadPIN(ctx, db, owner, false)
	if err != nil || credential.failed != 5 || !credential.lockedUntil.Valid {
		t.Fatalf("失败锁定未成功提交：%v", err)
	}
	if err = store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, owner, salt, digest, true) }); err != nil {
		t.Fatal(err)
	}
	next, err := hgSimReadPIN(ctx, db, owner, false)
	if err != nil || next.version != credential.version+1 || next.failed != 0 || next.lockedUntil.Valid {
		t.Fatalf("重置应吊销旧版本并清除锁定：%v", err)
	}
}

func TestHGSimPINRateRedis(t *testing.T) {
	addr := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	hostname, port, err := net.SplitHostPort(addr)
	if os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" || hostname != "127.0.0.1" || port == "6379" || err != nil {
		t.Skip("仅在已授权的独占 Redis 上验证")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr, DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	identity := util.GenerateBusinessID("SIMRATE")
	pin := &hgSimPINSecurity{redis: client}
	if err := pin.hgRate(ctx, "test", identity, 1); err != nil {
		t.Fatal(err)
	}
	if err := pin.hgRate(ctx, "test", identity, 1); hgerrors.Resolve(err).Code != hgerrors.HGCommonRateLimited {
		t.Fatalf("限流未生效：%v", err)
	}
	if err := client.Del(ctx, rkeys.HGSimPINRateKey("test", identity)).Err(); err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	if err := pin.hgRate(ctx, "test", identity, 1); hgerrors.Resolve(err).Code != hgerrors.HGCommonUnavailable {
		t.Fatalf("Redis 不可用必须拒绝授权：%v", err)
	}
}
