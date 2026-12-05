package commerce

import (
	"MLC_GO/internal/pkg/logHG"
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"errors"
	"sync"
	"time"
)

// HGExpiryWorker 管理一个环境内的有界过期/对账任务；停止时等待当前批次退出。
type HGExpiryWorker struct {
	cancel context.CancelFunc // 取消后续轮询与正在运行的有界 DB 查询。
	done   chan struct{}      // 工作协程退出信号。
	once   sync.Once          // 确保并发停止幂等。
}

// HGStartExpiryWorker 只由完成 debug 配置及迁移验证的装配层调用；批次20单，单次超时4秒。
func HGStartExpiryWorker(store *HGOrderStore) *HGExpiryWorker {
	return hgStartExpiryWorker(store, 5*time.Second)
}

// hgStartExpiryWorker 仅供隔离测试缩短轮询间隔；单批超时和数量不随间隔变化。
func hgStartExpiryWorker(store *HGOrderStore, interval time.Duration) *HGExpiryWorker {
	return hgStartCommerceBatch(store.HGExpiryBatch, interval, "隔离模拟订单过期补偿")
}

// HGStartFormalExpiryWorker 只在已装配正式渠道的环境启动。未确认的收款与退款保留待对账，绝不猜测。
func HGStartFormalExpiryWorker(checkout *HGFormalCheckout) *HGExpiryWorker {
	if !checkout.hgEnabled() {
		return nil
	}
	return hgStartCommerceBatch(checkout.hgExpiryBatch, 5*time.Second, "正式人民币订单对账")
}

func hgStartCommerceBatch(run func(context.Context) error, interval time.Duration, label string) *HGExpiryWorker {
	ctx, cancel := context.WithCancel(context.Background())
	w := &HGExpiryWorker{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				batch, stop := context.WithTimeout(ctx, 4*time.Second)
				if err := run(batch); err != nil && ctx.Err() == nil {
					logHG.ErrFInfo("%s存在未确认项，将按计划重试: %v", label, err)
				}
				stop()
			}
		}
	}()
	return w
}

func (s *HGFormalCheckout) hgExpiryBatch(ctx context.Context) error {
	if !s.hgEnabled() {
		return ErrHGPaymentUnavailable
	}
	rows, err := s.store.db.QueryContext(ctx, q.HGCommerceCheckoutDueSQL)
	if err != nil {
		return err
	}
	ids := make([]string, 0, 20)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var failures error
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		// 多 Pod 只能有一个领取，崩溃后 30 秒可再查；渠道调用和钱包操作各自有固定幂等键。
		claim, err := s.store.db.ExecContext(ctx, q.HGCommerceCheckoutClaimSQL, id)
		if err != nil {
			return errors.Join(failures, err)
		}
		n, err := claim.RowsAffected()
		if err != nil {
			return errors.Join(failures, err)
		}
		if n == 1 {
			failures = errors.Join(failures, s.hgReconcile(ctx, "", id))
		}
	}
	return failures
}

// Close 停止并等待当前轮询；必须在共享 MySQL 池关闭前调用。
func (w *HGExpiryWorker) Close() {
	if w != nil {
		w.once.Do(func() { w.cancel(); <-w.done })
	}
}
