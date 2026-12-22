package commerce

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	cfg "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

// hgSimTestStore 在独占测试库登记本次阶段并装配正式仓储，测试结束仅撤销本次登记。
func hgSimTestStore(t *testing.T, db *sql.DB, ctx context.Context) *HGSimTradeStore {
	t.Helper()
	deployment := util.GenerateBusinessID("SIMTEST")
	if _, err := db.ExecContext(ctx, q.HGSimFixtureRegisterDeploymentSQL, deployment, "debug"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := db.ExecContext(clean, q.HGSimFixtureRemoveDeploymentSQL, deployment); err != nil {
			t.Error(err)
		}
	})
	store, err := HGNewSimTradeStore(ctx, db, "sim-test-"+deployment, cfg.HGTradeSimulationConfig{
		DeploymentID: deployment, Environment: cfg.EnvDebug, AcceptNew: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.HGConfigureSimAddressKey(strings.Repeat("ac", 32)); err != nil {
		t.Fatal(err)
	}
	return store
}

// hgSimFixtureBuyer 创建仅用于隔离库的测试主体，保留财务夹具供本库守恒检查。
func hgSimFixtureBuyer(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	owner := util.GenerateBusinessID("SIMCARDUSER")
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureUserSQL, owner, owner, "isolated-fixture", "isolated-salt"); err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestHGSimBankAmountAndFreezing(t *testing.T) {
	debit := hgSimAccount{kind: hgSimAccountBuyer, balance: 5000000}
	credit := hgSimAccount{kind: hgSimAccountEscrow}
	debitAfter, creditAfter, err := hgSimTransferAmounts(debit, credit, 599900)
	if err != nil || debitAfter != 4400100 || creditAfter != 599900 {
		t.Fatalf("借贷计算错误：%d %d %v", debitAfter, creditAfter, err)
	}
	if _, _, err = hgSimTransferAmounts(debit, credit, 5000001); hgerrors.Resolve(err).Code != hgerrors.HGPaymentBalanceInsufficient {
		t.Fatal("业务账户不能透支")
	}
	debit.frozen = true
	if _, _, err = hgSimTransferAmounts(debit, credit, 1); hgerrors.Resolve(err).Code != hgerrors.HGPaymentCardFrozen {
		t.Fatal("冻结账户不能支出")
	}
	credit.balance = 1
	if _, got, err := hgSimTransferAmounts(credit, debit, 1); err != nil || got != debit.balance+1 {
		t.Fatal("冻结的原卡仍必须接收原路退款")
	}
}

func TestHGSimBankActivationMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, 123)
	store := hgSimTestStore(t, db, ctx)
	owner := util.GenerateBusinessID("SIMCARDUSER")
	other := util.GenerateBusinessID("SIMOTHER")
	if _, err := db.ExecContext(ctx, q.HGCommerceFixtureUserSQL, owner, owner, "isolated-fixture", "isolated-salt"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{100, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			if n == 1000 {
				owner = util.GenerateBusinessID("SIMCARDUSER")
				if _, err := db.ExecContext(ctx, q.HGCommerceFixtureUserSQL, owner, owner, "isolated-fixture", "isolated-salt"); err != nil {
					t.Fatal(err)
				}
			}
			start := make(chan struct{})
			results := make(chan HGSimCardView, n)
			failures := make(chan error, n)
			var running sync.WaitGroup
			for i := 0; i < n; i++ {
				running.Add(1)
				go func() {
					defer running.Done()
					<-start
					card, err := store.HGActivateSimCard(ctx, owner)
					if err != nil {
						failures <- err
						return
					}
					results <- card
				}()
			}
			close(start)
			running.Wait()
			close(failures)
			close(results)
			if err := <-failures; err != nil {
				t.Fatal(err)
			}
			var id string
			for card := range results {
				if id == "" {
					id = card.ID
				}
				if card.ID != id || card.BalanceMinor != 5000000 {
					t.Fatalf("并发发放结果不符：余额=%d，是否同一卡=%t", card.BalanceMinor, card.ID == id)
				}
			}
			var entries uint64
			var sum int64
			if err := db.QueryRowContext(ctx, q.HGSimFixtureInitBalanceSQL, owner).Scan(&entries, &sum); err != nil || entries != 2 || sum != 0 {
				t.Fatalf("每人只允许一组平衡分录：条数=%d，分录和=%d，错误=%v", entries, sum, err)
			}
			page, err := store.HGSimCardEntries(ctx, owner, id, "")
			if err != nil || len(page.Items) != 1 || page.Items[0].DeltaMinor != 5000000 {
				t.Fatalf("本人初始流水未确认：笔数=%d，错误=%v", len(page.Items), err)
			}
			if _, err = store.HGSimCardEntries(ctx, other, id, ""); hgerrors.Resolve(err).Code != hgerrors.HGCommonNotFound {
				t.Fatal("他人卡流水必须不可见")
			}
		})
	}
}
