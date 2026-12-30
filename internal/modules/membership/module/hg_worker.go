package module

import (
	"context"
	"sync"
	"time"

	"MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/pkg/logHG"
)

// HGWorker 运行有界付费会员履约补偿与订阅到期收敛任务。权益有效性不依赖本任务即时执行。
type HGWorker struct {
	service *service.HGSubscriptionService // 订阅权威服务。
	stop    context.Context                // 停止信号上下文。
	cancel  context.CancelFunc             // 取消函数。
	done    chan struct{}                  // 后台循环退出确认。
	once    sync.Once                      // 保证 Close 幂等。
}

// HGNewSubscriptionWorker 创建尚未启动的会员后台工作者。
func HGNewSubscriptionWorker(svc *service.HGSubscriptionService) *HGWorker {
	stop, cancel := context.WithCancel(context.Background())
	return &HGWorker{service: svc, stop: stop, cancel: cancel, done: make(chan struct{})}
}

// Start 启动单后台循环，每 2 秒处理最多 20 笔履约重试和 500 笔到期订阅。
func (w *HGWorker) Start() {
	if w == nil || w.service == nil {
		return
	}
	go func() {
		defer close(w.done)
		for {
			select {
			case <-w.stop.Done():
				return
			default:
			}
			runCtx, cancel := context.WithTimeout(w.stop, 8*time.Second)
			if _, err := w.service.HGRetryPending(runCtx); err != nil && runCtx.Err() == nil {
				logHG.ErrFInfo("等待会员履约的批次未完成")
			}
			if _, err := w.service.HGExpireDue(runCtx); err != nil && runCtx.Err() == nil {
				logHG.ErrFInfo("会员到期检查批次未完成")
			}
			cancel()
			select {
			case <-w.stop.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Close 停止后台循环并等待当前批次退出，供主进程在关闭 MySQL 前调用。
func (w *HGWorker) Close() {
	if w == nil || w.cancel == nil {
		return
	}
	w.once.Do(func() { w.cancel() })
	select {
	case <-w.done:
	case <-time.After(10 * time.Second):
		logHG.ErrFInfo("会员履约与到期任务停止超时")
	}
}
