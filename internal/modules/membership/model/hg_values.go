package model

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"
)

// HGMaxExperience 是新成长事务允许的最高累计整数 EXP。
const HGMaxExperience uint64 = 9_000_000_000_000_000

// HGExperienceAfter 计算合法的新增或冲正结果，拒绝溢出或负余额。
func HGExperienceAfter(current uint64, delta int64) (uint64, error) {
	if current > HGMaxExperience {
		return 0, errors.New("成长余额超出规格上限")
	}
	if delta < 0 {
		debit := uint64(-(delta + 1)) + 1 // 同样支持检查最小 int64。
		if debit > current {
			return 0, errors.New("成长撤销超过可用余额")
		}
		return current - debit, nil
	}
	if uint64(delta) > HGMaxExperience-current {
		return 0, errors.New("成长发放超过规格上限")
	}
	return current + uint64(delta), nil
}

// HGPersistedTime 按 MySQL DATETIME(3) 约定截断为 UTC 毫秒。
func HGPersistedTime(value time.Time) time.Time { return value.UTC().Truncate(time.Millisecond) }

// HGIdentityDigest 对含作用域的有序文本字段生成业务摘要。前缀保留各字段边界。
func HGIdentityDigest(scope string, fields ...string) [sha256.Size]byte {
	hash := sha256.New()
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(scope)))
	_, _ = hash.Write(length[:])
	_, _ = hash.Write([]byte(scope))
	for _, field := range fields {
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		_, _ = hash.Write(length[:])
		_, _ = hash.Write([]byte(field))
	}
	var digest [sha256.Size]byte
	_ = hash.Sum(digest[:0])
	return digest
}
