/*
* @Author: GangHuang harleysor@qq.com
* @Date: 2026-01-21 21:17:38
 * @LastEditors: Harley harelysoa@qq.com
 * @LastEditTime: 2026-09-01 08:59:50
* @FilePath: /MLC_GO/internal/pkg/redis/hg_redis_key.go
* @Description: 这是默认设置,请设置`customMade`, 打开koroFileHeader查看配置 进行设置: https://github.com/OBKoro1/koro1FileHeader/wiki/%E9%85%8D%E7%BD%AE
*/
package PersistenceRedisPackage

import (
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"strings"
)

const (
	VideoInteractionStateKeyPrefix          = "video:interaction:state:"
	VideoInteractionCountKeyPrefix          = "video:interaction:count:"
	UserFollowStateKeyPrefix                = "user:follow:state:"
	UserFollowCountKeyPrefix                = "user:follow:count:"
	InteractionReprojectLeaseKeyPrefix      = "interaction:reproject:{control}:lease:"
	InteractionReprojectCheckpointKeyPrefix = "interaction:reproject:{control}:checkpoint:"
	CoinJobLeaseKeyPrefix                   = "coin:jobs:{global}:lease:"
	CrawlerTaskLeaseKeyPrefix               = "crawler:tasks:lease:"
	VideoDanmakuTicketKeyPrefix             = "video:danmaku:ticket:"
	VideoDanmakuBroadcastChannelPrefix      = "video:danmaku:broadcast:"
	VideoDanmakuRecentStreamKeyPrefix       = "video:danmaku:recent:"
	VideoDanmakuRecentOffsetKeyPrefix       = "video:danmaku:recent-offset:"
	APIGatewayIPRateKeyPrefix               = "api_gateway:v1:rate:ip:"
	BilibiliAuthorProfileKeyPrefix          = "bilibili:author:profile:"
	BilibiliAuthorStatsKeyPrefix            = "bilibili:author:stats:"
	BilibiliAuthorVideosKeyPrefix           = "bilibili:author:videos:"
	VideoRecommendCardKeyPrefix             = "video:recommend:card:"
	IAMPermissionKeyPrefix                  = "iam:permission:v1:"
	IAMMFAAttemptKeyPrefix                  = "iam:mfa:attempt:"
	HGUserDeleteFenceKeyPrefix              = "user:delete:fence:"
	hgCommerceSummaryKeyPrefix              = "commerce:public:summary:v2:" // 新摘要包含类目文案和可响应尺寸的媒体元数据。
	hgCommerceTemplateKeyPrefix             = "commerce:category:template:v1:"
	hgSimPINRateKeyPrefix                   = "commerce:sim:pin:rate:v1:"
)

// HGCommerceSummaryKey 仅按公开商品与权威版本存储展示摘要；不同版本永不混用。
func HGCommerceSummaryKey(product string, version uint64) string {
	return fmt.Sprintf("%s%s:%d", hgCommerceSummaryKeyPrefix, product, version)
}

// HGCommerceTemplateKey 只缓存已发布模板；发布时间区分同一类目 ID 被换走后重建的同版本。
func HGCommerceTemplateKey(category, productType string, version uint32, publishedMillis int64) string {
	return fmt.Sprintf("%s%s:%s:%d:%d", hgCommerceTemplateKeyPrefix, category, productType, version, publishedMillis)
}

// HGUserDeleteFenceKey 标记用户删除期间及旧令牌有效期内不可再认证的账号。
func HGUserDeleteFenceKey(userID string) string {
	return HGUserDeleteFenceKeyPrefix + hgRedisKeyDigest(userID)
}

// GetIAMPermissionKey 使用 MySQL 同事务策略版本隔离旧授权，摘要隐藏用户和作用域标识。
func GetIAMPermissionKey(revision uint64, userID, permission, scopeType, scopeID string) string {
	return fmt.Sprintf("%s%d:%s", IAMPermissionKeyPrefix, revision, hgRedisKeyDigest(userID+"\x00"+permission+"\x00"+scopeType+"\x00"+scopeID))
}

// GetIAMMFAAttemptKey 以摘要隔离管理员验证码失败计数。
func GetIAMMFAAttemptKey(userID string) string {
	return IAMMFAAttemptKeyPrefix + hgRedisKeyDigest(userID)
}

// HGSimPINRateKey 分隔模拟支付限流维度，不在 Redis key 中暴露设备或会话标识。
func HGSimPINRateKey(scope, identity string) string {
	return hgSimPINRateKeyPrefix + scope + ":" + hgRedisKeyDigest(identity)
}

// GetAPIGatewayIPRateKey 返回不暴露原始来源 IP 的模块级限流 key。
func GetAPIGatewayIPRateKey(module, sourceIP string) string {
	return fmt.Sprintf("%s%s:%s", APIGatewayIPRateKeyPrefix, module, hgRedisKeyDigest(sourceIP))
}

// GetVideoDanmakuTicketKey 返回单次 WebSocket 票据 key；ticket 是随机值，不使用业务 ID 作为热点 hash tag。
func GetVideoDanmakuTicketKey(ticket string) string { return VideoDanmakuTicketKeyPrefix + ticket }

// GetVideoDanmakuBroadcastChannel 将同一视频的跨实例广播限制在实际订阅该房间的网关。
func GetVideoDanmakuBroadcastChannel(videoID string) string {
	return fmt.Sprintf("%s{%s}:v2", VideoDanmakuBroadcastChannelPrefix, videoID)
}

// GetVideoDanmakuRecentStreamKey 返回只保留近期弹幕的 Redis Stream key。
func GetVideoDanmakuRecentStreamKey(videoID string) string {
	return fmt.Sprintf("%s{%s}", VideoDanmakuRecentStreamKeyPrefix, videoID)
}

// GetVideoDanmakuRecentOffsetKey 返回近期投影的 Kafka partition offset 水位。
func GetVideoDanmakuRecentOffsetKey(videoID string) string {
	return fmt.Sprintf("%s{%s}", VideoDanmakuRecentOffsetKeyPrefix, videoID)
}

func GetVideoInteractionStateKey(userID string, submissionID string) string {
	return fmt.Sprintf("%s{%s}:%s", VideoInteractionStateKeyPrefix, submissionID, userID)
}

func GetInteractionReprojectLeaseKey(stream string) string {
	return InteractionReprojectLeaseKeyPrefix + stream
}

func GetInteractionReprojectCheckpointKey(stream string) string {
	return InteractionReprojectCheckpointKeyPrefix + stream
}

func GetCoinJobLeaseKey(task string) string { return CoinJobLeaseKeyPrefix + task }

// GetCrawlerTaskLeaseKey returns one independently distributed lease key per persisted task definition.
func GetCrawlerTaskLeaseKey(taskID uint64) string {
	return fmt.Sprintf("%s{%d}", CrawlerTaskLeaseKeyPrefix, taskID)
}

func GetVideoInteractionCountKey(submissionID string) string {
	return fmt.Sprintf("%s{%s}", VideoInteractionCountKeyPrefix, submissionID)
}

func GetUserFollowStateKey(followerID string, followeeID string) string {
	return fmt.Sprintf("%s{%s}:%s", UserFollowStateKeyPrefix, followeeID, followerID)
}

func GetUserFollowCountKey(followeeID string) string {
	return fmt.Sprintf("%s{%s}", UserFollowCountKeyPrefix, followeeID)
}

// GetBilibiliAuthorProfileKey 返回作者公开资料缓存 key。
func GetBilibiliAuthorProfileKey(userID string) string {
	return BilibiliAuthorProfileKeyPrefix + hgRedisKeyDigest(userID)
}

// GetBilibiliAuthorStatsKey 返回作者统计缓存 key。
func GetBilibiliAuthorStatsKey(userID string) string {
	return BilibiliAuthorStatsKeyPrefix + hgRedisKeyDigest(userID)
}

// GetBilibiliAuthorVideosKey 返回作者视频页缓存 key；摘要避免超长游标和特殊字符污染 key namespace。
func GetBilibiliAuthorVideosKey(userID, cursor string, pageSize int) string {
	return fmt.Sprintf("%s%s:%d:%s", BilibiliAuthorVideosKeyPrefix, hgRedisKeyDigest(userID), pageSize, hgRedisKeyDigest(cursor))
}

// GetVideoRecommendCardKey 返回视频推荐公开卡片缓存 key；按 submission 分散，避免全局热点 Hash。
func GetVideoRecommendCardKey(submissionID string) string {
	return VideoRecommendCardKeyPrefix + hgRedisKeyDigest(submissionID)
}

func hgRedisKeyDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%x", digest[:12])
}

// GetFeedShard 把海量 Feed 打散到多个 redis zset，避免单个 zset 体积过大
// 把一个 submissionID 稳定地映射到 0 ~ shardCount-1 中的某一个分片（shard）。只要 submissionID 不变、shardCount 不变，它每次计算出来的 shard 都一样
//
//	@param submissionID
//	@param shardCount
//	@return int
func GetFeedShard(submissionID string, shardCount int) int {
	// 同一个 submissionID 永远落到同一个 shard；shardCount=1 直接返回 0，不分片。
	if shardCount <= 1 {
		return 0
	}
	// FNV‑32a 哈希算法，把任意长度的数据转换成一个固定大小整数的函数。对submissionID做 hash 取模，分配分片编号。
	hasher := fnv.New32a()
	// 把 submissionID 的字节数据输入到 Hash 算法中。
	_, _ = hasher.Write([]byte(submissionID))
	// hasher.Sum32()： 拿到最终的 32 位 Hash 值
	return int(hasher.Sum32() % uint32(shardCount))
}

// GetFeedPublishedZSetKey 返回版本化分片 Feed ZSET；hash tag 将同 shard 的 Lua keys 固定到同一 slot。
func GetFeedPublishedZSetKey(generation string, shard int) string {
	return fmt.Sprintf("feed:%s:{feed-%04d}:published", generation, shard)
}

// GetFeedOffsetWatermarkKey 返回每个 Feed shard 的 Kafka partition offset 水位 Hash。
func GetFeedOffsetWatermarkKey(generation string, shard int) string {
	return fmt.Sprintf("feed:%s:{feed-%04d}:offsets", generation, shard)
}

// GetStatisticShard 将 Kafka partition 稳定分散到统计 counter shards。
// 目的：同一个 kafka partition 的所有消息，落到同一个 Redis 分片。
// ：打散大流量，避免单 Redis key 成为热 key，对应 yaml 注释里「64 分片 ZSET，避免全局热 key」。
//
//	@param partition kafka 消息所在分区编号
//	@param shardCount 统计模块 Redis 分片总数（比如 64 分片）
//	@return int
func GetStatisticShard(partition int32, shardCount int) int {
	if shardCount <= 1 {
		return 0
	}
	if partition < 0 {
		partition = -partition
	}
	return int(partition) % shardCount
}

// GetVideoEventCounterKey 返回版本化统计分片 Hash。
func GetVideoEventCounterKey(generation string, shard int) string {
	return fmt.Sprintf("statistic:%s:{stat-%04d}:events", generation, shard)
}

// GetVideoStatisticOffsetWatermarkKey 返回统计分片的 Kafka offset 水位 Hash。
func GetVideoStatisticOffsetWatermarkKey(generation string, shard int) string {
	return fmt.Sprintf("statistic:%s:{stat-%04d}:offsets", generation, shard)
}

/*
验证码：
auth:code:{phone}                → string，TTL 5min

验证码频控：
auth:code:limit:phone:{phone}    → int，TTL 1min
auth:code:limit:ip:{ip}          → int，TTL 1min

登录态：
auth:token:{userId}:{jti}        → string，TTL = access token TTL
auth:refresh:{userId}:{jti}      → string，TTL = refresh token TTL
*/

type HGCacheKey string //TODO: https://www.qianwen.com/chat/2178247bfccf4511b6957cb4c7ca9227
// 为该类型定义字符串常量（这就是“自定义字符串枚举”）
const (
	StatusPending HGCacheKey = "pending"
	StatusActive  HGCacheKey = "active"
	StatusClosed  HGCacheKey = "closed"
)

const (
	AuthCodePhoneLimitKey    = "auth:code:limit:phone:"    // TODO：要改为注册发送的验证码Key
	AuthLoginVerifyCodekKey  = "auth:login:verify:code:"   // 登录验证码Key：手机、邮箱
	AuthResetPasswordCodeKey = "auth:reset:password:code:" // 忘记密码验证码Key：手机、邮箱
	AuthCodeIPLimitKey       = "auth:code:limit:phone:"
	AuthTokenKey             = "auth:token:"
	AuthRefreshKey           = "auth:refresh:"
	HGAuthSessionKey         = "auth:session:"            // 用户 ID + 会话 ID；不存在表示整会话已撤销。
	HGAuthSessionIndexKey    = "auth:session:index:"      // 单应用内按最近续期时间排列的有效会话 ID；最多 100 个。
	HGAuthSessionProofKey    = "auth:session:generation:" // 恢复后签发的会话代际；旧版缺省为零，不允许续签抬升。

	UserListKey        = "user:list:cursor:%d:size:%d" // user:list:{cursor}:{size} 获取注册用户列表的Key
	UserListPatternKey = "user:list:cursor:*:size:*"   // 删除用户列表分页缓存时使用
	UserListTotalKey   = "user:list:total"

	LoginCodeKey      = "login:code:"
	LoginMultiportKey = "token:" //token+多端登录控制key

	VideoUploadSessionKeyPrefix  = "video_upload:session:"
	VideoUploadUserRateKeyPrefix = "video_upload:rate:user:"
	VideoUploadIPRateKeyPrefix   = "video_upload:rate:ip:"
	// 提交任务锁，防止用户重复提交任务【视频上传草稿】
	VideoUploadSubmitLockKeyPrefix   = "video_upload:submit_lock:"
	VideoUploadSubmitResultKeyPrefix = "video_upload:submit_result:"
	VideoUploadListPageKeyPrefix     = "video_upload:list:cursor:"
	VideoUploadListPagePatternKey    = "video_upload:list:cursor:*"
	// VideoStatusCounterKey 用 Redis Hash 按稿件状态维护视频列表计数，避免高并发列表总数查询打到 MySQL COUNT(*)。
	VideoStatusCounterKey = "video_status_counter"
	// FeedPublishedZSetKey 保存已发布视频，score 为发布时间毫秒，member 为 submission_id。
	// {global} 让 ZSET 与幂等 key 在 Redis Cluster 中可通过同一 hash tag 落到同一 slot，满足 Lua 原子执行约束。
	FeedPublishedZSetKey     = "feed:{global}:published"
	FeedIdempotencyKeyPrefix = "feed:{global}:idempotency:"
	// VideoEventCounterKey 按事件名维护预聚合计数，避免实时扫描亿级业务表。
	VideoEventCounterKey               = "statistic:{video}:events"
	VideoStatisticIdempotencyKeyPrefix = "statistic:{video}:idempotency:"
	// OpsBilibiliActiveTagListKey 缓存动画页启用标签，写操作提交后直接删除该固定 key。
	OpsBilibiliActiveTagListKey        = "ops:bilibili:douga_tags:active"
	OpsAssetWriteOperatorRateKeyPrefix = "ops:asset:write:rate:operator:"
	OpsAssetWriteIPRateKeyPrefix       = "ops:asset:write:rate:ip:"
	VideoCommentImageUserRateKeyPrefix = "video_comment:image:rate:user:"
	VideoCommentImageIPRateKeyPrefix   = "video_comment:image:rate:ip:"
)

// GetFeedIdempotencyKey 生成 Feed 投影事件幂等 key。
func GetFeedIdempotencyKey(eventID string) string {
	return FeedIdempotencyKeyPrefix + eventID
}

// GetVideoStatisticIdempotencyKey 生成视频统计事件幂等 key。
func GetVideoStatisticIdempotencyKey(eventID string) string {
	return VideoStatisticIdempotencyKeyPrefix + eventID
}

/* lua脚本 */
const (
	// 登录验证码和ip次数， TODO：有临界突刺问题，用 TokenBucketRateLimitLuaScript 这个，这个解决了
	SmsLuaScript = `
	local current = redis.call("INCR", KEYS[1])
	if current == 1 then
		redis.call("EXPIRE", KEYS[1], ARGV[1])
	end

	return current
	`
)

// 可选：实现 String() 方法（其实可以直接用 string(s)）
func (key HGCacheKey) String() string {
	return string(key)
}
func GetRedisVerifyCodeKey(value string) string {
	// TODO: 这个需要改进下，因为该验证码用于注册，不是登录后面修改下
	return fmt.Sprintf("%s%s", AuthCodePhoneLimitKey, value)
}

// GetRedisEmailVerifyCodeKey 生成邮箱验证码的 Redis key。
// 使用独立前缀与邮箱摘要隔离验证码，不在 Redis 键名中暴露收件地址。
func GetRedisEmailVerifyCodeKey(email string) string {
	return "auth:email:register:v2:" + hgRedisKeyDigest(email)
}

// HGEmailSendLimitKey 对同一收件地址共享发信冷却，摘要不暴露地址。
func HGEmailSendLimitKey(email string) string {
	return "auth:email:send:" + hgRedisKeyDigest(strings.ToLower(email))
}

// HGEmailGlobalSendLimitKey 限制邮件服务整体请求量。
const HGEmailGlobalSendLimitKey = "auth:email:send:global:v1"

// HGRecoveryCodeKey 绑定与找回各有独立命名空间，邮箱值仅服务端读取，不进入 key。
func HGRecoveryCodeKey(userID, purpose string) string {
	return "auth:mfa:recovery:" + hgRedisKeyDigest(userID+"\x00"+purpose)
}
func GetCacheKey(prefix string, value string) string {
	return fmt.Sprintf("%s%s", prefix, value)
}
func GetMultiportKey(uid int64, device string) string {
	key := fmt.Sprintf("%s%d:%s", LoginMultiportKey, uid, device)
	return key
}

// 自定义方法：接收任意数量的字符串参数，拼接成一个字符串
// 使用 Go 的变长参数（variadic parameters）: strs ...string
func (key HGCacheKey) WithSuffixes(strs ...string) string {
	base := key.String()
	if len(strs) == 0 {
		return base
	}
	// 将所有传入的字符串用 "-" 连接（你也可以用空格、逗号等）
	suffix := strings.Join(strs, "-")
	return base + "_" + suffix
}

// 可选：验证是否是合法值
func (key HGCacheKey) CacheKey() bool {
	switch key {
	case StatusPending, StatusActive, StatusClosed:
		return true
	default:
		return false
	}
}
