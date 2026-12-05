package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	hgredis "MLC_GO/internal/pkg/redis"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"hash/crc32"
	"time"
)

const hgMaxCachedTemplateBytes = 256 << 10 // 超出 256 KiB 的合法快照只由 MySQL 提供。

// hgReadCachedTemplate 缓存单个已发布快照；商家当前继承模板不通过此方法读取。
func (s *HGService) hgReadCachedTemplate(ctx context.Context, category, kind string, pinned uint32) (HGCategoryTemplate, error) {
	if s.templateCache == nil {
		return hgReadTemplate(ctx, s.repo.db, category, kind, pinned, false)
	}
	query, args := q.HGCommerceTemplatePointerSQL, []any{category, kind}
	if pinned != 0 {
		query, args = q.HGCommerceTemplatePinnedPointerSQL, append(args, pinned)
	}
	var version uint32
	var publishedAt sql.NullTime
	err := s.repo.db.QueryRowContext(ctx, query, args...).Scan(&version, &publishedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HGCategoryTemplate{}, err
	}
	if !publishedAt.Valid {
		// 不缓存不存在的版本、历史隐式空模板，或没有可靠发布时间的历史行。
		return hgReadTemplate(ctx, s.repo.db, category, kind, pinned, false)
	}
	key := hgredis.HGCommerceTemplateKey(category, kind, version, publishedAt.Time.UnixMilli())
	call, cancel := context.WithTimeout(ctx, hgCatalogCacheBudget)
	defer cancel()
	raw, cacheErr := s.templateCache.GetFromRedisV2(key, call)
	var item HGCategoryTemplate
	if cacheErr == nil && len(raw) != 0 && len(raw) <= hgMaxCachedTemplateBytes && json.Unmarshal([]byte(raw), &item) == nil &&
		item.CategoryID == category && item.ProductType == kind && item.Version == version && item.Published && item.Rules == nil &&
		(item.TemplateFingerprint == "" || hgValidTemplateFingerprint(item.TemplateFingerprint)) && item.Attributes != nil && len(item.Attributes) <= hgMaxTemplateAttrs {
		return item, nil
	}
	var attributes, rules, hash []byte
	err = s.repo.db.QueryRowContext(ctx, q.HGCommerceTemplateCachePayloadSQL, category, kind, version, publishedAt.Time).Scan(&attributes, &rules, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// 查指针与回源之间类目可能被改名；不能把新行填进旧键。
		return hgReadTemplate(ctx, s.repo.db, category, kind, pinned, false)
	}
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	item = HGCategoryTemplate{CategoryID: category, ProductType: kind, Version: version, Published: true}
	if err = hgDecodeTemplate(&item, attributes, rules, hash, false); err != nil {
		return HGCategoryTemplate{}, err
	}
	if cacheErr == nil && call.Err() == nil {
		if encoded, err := json.Marshal(item); err == nil && len(encoded) <= hgMaxCachedTemplateBytes {
			// 变更后旧键自然过期；按键抖动，不集中在相同种子版本的同一秒。
			ttl := 4*time.Hour + time.Duration(crc32.ChecksumIEEE([]byte(key))%180)*time.Second
			_ = s.templateCache.SetToRedisV2(key, json.RawMessage(encoded), ttl, call)
		}
	}
	return item, nil
}
