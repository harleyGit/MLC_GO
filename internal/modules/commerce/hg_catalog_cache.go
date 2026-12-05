package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	"context"
	"encoding/json"
	"time"
)

const hgCatalogCacheBudget = 50 * time.Millisecond // 缓存调用的上下文预算；套接字超时仍由共享 Redis 客户端配置。

type hgCatalogCache interface {
	GetFromRedisV2(string, ...context.Context) (string, error)
	SetToRedisV2(string, any, time.Duration, ...context.Context) error
}

// HGWithCatalogCache 在启动期装配已有 Redis 连接池，不缓存订单、草稿、价格权威或实时库存。
func (s *HGService) HGWithCatalogCache(redis *hgredis.RedisService) *HGService {
	if redis != nil && redis.Client() != nil {
		s.cache = redis
		// WithTimeout 只派生命令客户端，共享原连接池；生命周期仍由原 RedisService 管理。
		s.templateCache = hgredis.HGNewRedisServiceWithClient(redis.Client().WithTimeout(hgCatalogCacheBudget))
	}
	return s
}

// hgCachedSummary 在命中 Redis 前始终由 MySQL 确认店铺、类目与当前商品仍公开。
func (s *HGService) hgCachedSummary(ctx context.Context, product string) (HGProduct, bool, error) {
	if s.cache == nil {
		return HGProduct{}, false, nil
	}
	state, err := hgProductState(s.repo.db.QueryRowContext(ctx, q.HGCommercePublicOneSQL, product))
	if err != nil {
		return HGProduct{}, false, hgPublicMissing(err)
	}
	callCtx, cancel := context.WithTimeout(ctx, hgCatalogCacheBudget)
	defer cancel()
	raw, cacheErr := s.cache.GetFromRedisV2(hgredis.HGCommerceSummaryKey(product, state.Version), callCtx)
	var item HGProduct
	if cacheErr != nil || len(raw) == 0 || len(raw) > 64<<10 || json.Unmarshal([]byte(raw), &item) != nil ||
		item.ProductID != product || item.Version != state.Version || item.PublishedVersion != state.PublishedVersion {
		return HGProduct{}, false, nil
	}
	return item, true, nil
}

func (s *HGService) hgRememberSummary(ctx context.Context, p HGProduct) {
	if s.cache == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, hgCatalogCacheBudget)
	defer cancel()
	// 商品版本变动后旧 key 不再可访问，TTL 抖动用于自动回收，无需删除或扫描旧 key。
	ttl := (90 + time.Duration(p.Version%30)) * time.Second
	_ = s.cache.SetToRedisV2(hgredis.HGCommerceSummaryKey(p.ProductID, p.Version), p, ttl, callCtx)
}
