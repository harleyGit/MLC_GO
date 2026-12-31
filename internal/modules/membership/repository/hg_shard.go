package repository

import (
	"database/sql"
	"hash/fnv"
)

const hgMembershipShardCount = 1024

// HGUserRoute 记录规范用户标识的逻辑分片及当前单库连接。
type HGUserRoute struct {
	RoutingVersion uint64  // 当前虚拟分片到物理库的映射版本，初始单库为 1。
	Shard          uint16  // 虚拟分片号，固定 FNV-1a 32 位散列对 1024 取模。
	DB             *sql.DB // 权威连接池。单库布局的全部虚拟分片指向同一池。
}

// HGRouteUser 根据权威身份系统返回的规范 ID 寻址。函数按 UTF-8 字节处理，不调整大小写。
func (r *HGRepository) HGRouteUser(canonicalUserID string) HGUserRoute {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(canonicalUserID))
	return HGUserRoute{RoutingVersion: 1, Shard: uint16(hash.Sum32() % hgMembershipShardCount), DB: r.db}
}
