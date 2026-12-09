package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

// hgConfigureLegacyIMCleanup 只在隔离 debug 显式开启；私有附件回收不得复用旧上传、审核或新媒体清理身份。
func hgConfigureLegacyIMCleanup() (*HGSeaweedStore, error) {
	if os.Getenv("SERVER_ENV") != "debug" || os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP") != "true" {
		return nil, nil
	}
	hgBucket := os.Getenv("MLC_IM_S3_BUCKET") // 以 IM 既有受信配置确认桶，不从记录或请求提取。
	hgKey := os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP_ACCESS_KEY")
	hgSecret := os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP_SECRET_KEY")
	if os.Getenv("MLC_IM_REALTIME_ENABLED") != "true" || os.Getenv("MLC_IM_MEDIA_ENABLED") != "true" ||
		hgBucket == "" || hgBucket == os.Getenv("MLC_MEDIA_S3_BUCKET") ||
		hgKey == "" || hgSecret == "" || hgKey == os.Getenv("MLC_IM_S3_ACCESS_KEY") ||
		hgKey == os.Getenv("MLC_IM_REVIEW_S3_ACCESS_KEY") || hgKey == os.Getenv("MLC_MEDIA_S3_ACCESS_KEY") ||
		hgKey == os.Getenv("MLC_MEDIA_CLEANUP_S3_ACCESS_KEY") || hgKey == os.Getenv("MLC_MEDIA_READ_S3_ACCESS_KEY") {
		return nil, errors.New("旧 IM 清理要求启用 IM 媒体及独立私有桶和清理身份")
	}
	return HGNewSeaweedStore(os.Getenv("MLC_IM_S3_ENDPOINT"), os.Getenv("MLC_IM_S3_REGION"), hgBucket, hgKey, hgSecret)
}

// hgLegacyIMID 只接受盘点协议中的 32 位大写十六进制附件 ID。
func hgLegacyIMID(hgRawID string) ([]byte, error) {
	hgID, hgErr := hex.DecodeString(hgRawID)
	if hgErr != nil || len(hgID) != 16 || strings.ToUpper(hgRawID) != hgRawID {
		return nil, HGErrInvalid
	}
	return hgID, nil
}

// hgLockLegacyIM 锁定本人已封存并无活动直传、审核的记录，校验原对象键但不改变附件状态。
func hgLockLegacyIM(hgCtx context.Context, hgTx *sql.Tx, hgActor string, hgID []byte) (string, string, error) {
	var hgPutKey, hgReadKey string // 服务端生成的隔离/封存对象键，仅内部使用。
	if hgErr := hgTx.QueryRowContext(hgCtx, SQL.HGMediaLegacyIMCleanupLockSQL, hgID, hgActor).Scan(&hgPutKey, &hgReadKey); hgErr != nil {
		if errors.Is(hgErr, sql.ErrNoRows) {
			return "", "", HGErrConflict
		}
		return "", "", hgErr
	}
	hgSuffix := hex.EncodeToString(hgID)
	if hgPutKey != "quarantine/"+hgSuffix || hgReadKey != "sealed/"+hgSuffix {
		return "", "", HGErrConflict
	}
	return hgPutKey, hgReadKey, nil
}
