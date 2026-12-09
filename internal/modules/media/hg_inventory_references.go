package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"encoding/hex"
	"strconv"
	"strings"
)

const (
	hgInventoryReferenced       = "referenced"   // 已确认存在业务引用。
	hgInventoryUnreferenced     = "unreferenced" // 当前权威关联中未发现引用，不是删除授权。
	hgInventoryReferenceUnknown = "unknown"      // 无当前登记或无法确认业务依赖，不按无引用处理。
)

// hgAnnotateInventoryReferences 只为当前页按来源批量补查。查询失败或行被并发移除时保留未知。
func (s *HGService) hgAnnotateInventoryReferences(ctx context.Context, hgActor string, hgItems []HGInventoryItem) {
	if len(hgItems) == 0 || len(hgItems) > 50 {
		return
	}
	for hgSource, hgQuery := range [...]string{
		hgInventoryNew: SQL.HGMediaInventoryNewReferenceSQL, hgInventoryMall: SQL.HGMediaInventoryMallReferenceSQL,
		hgInventoryVideo: SQL.HGMediaInventoryVideoReferenceSQL, hgInventoryIM: SQL.HGMediaInventoryIMReferenceSQL,
		hgInventoryCommerce: SQL.HGMediaInventoryCommerceReferenceSQL, hgInventoryCategory: SQL.HGMediaInventoryCategoryReferenceSQL,
	} {
		if hgQuery != "" && ctx.Err() == nil {
			s.hgAnnotateInventorySource(ctx, hgActor, hgItems, hgSource, hgQuery)
		}
	}
}

// hgAnnotateInventorySource 匹配同一来源的主键，不能将一个来源的结果应用到另一个来源。
func (s *HGService) hgAnnotateInventorySource(ctx context.Context, hgActor string, hgItems []HGInventoryItem, hgSource int, hgQuery string) {
	hgPositions := make(map[string]int, len(hgItems))                                                                          // 当前来源的 ID 到页内下标，其他来源同 ID 不冲突。
	hgArgs := make([]any, 0, len(hgItems))                                                                                     // 仅绑定当前页已知主键；数值和二进制列使用原类型。
	hgIM := hgSource == hgInventoryIM                                                                                          // 私有附件另投影撤销及审核、直传截止的布尔状态。
	hgOwnerScoped := hgIM || hgSource == hgInventoryMall || hgSource == hgInventoryCommerce || hgSource == hgInventoryCategory // 只投影本人标记，不返回上传者。
	if hgOwnerScoped {
		hgArgs = append(hgArgs, hgActor)
	}
	for hgIndex := range hgItems {
		hgItem := &hgItems[hgIndex]
		if hgItem.Source != hgInventorySources[hgSource] {
			continue
		}
		switch hgSource {
		case hgInventoryNew:
			hgArgs = append(hgArgs, hgItem.ID)
		case hgInventoryIM:
			hgID, hgErr := hex.DecodeString(hgItem.ID)
			if hgErr != nil || len(hgID) != 16 {
				continue
			}
			hgArgs = append(hgArgs, hgID)
		default:
			hgID, hgErr := strconv.ParseUint(hgItem.ID, 10, 64)
			if hgErr != nil || hgID == 0 {
				continue
			}
			hgArgs = append(hgArgs, hgID)
		}
		hgPositions[hgItem.ID] = hgIndex
	}
	if len(hgPositions) == 0 {
		return
	}
	hgRows, hgErr := s.db.QueryContext(ctx, hgQuery+strings.Repeat("?,", len(hgPositions)-1)+"?"+SQL.HGMediaInventoryReferenceTail, hgArgs...)
	if hgErr != nil {
		return
	}
	defer hgRows.Close()
	hgResults := make(map[int]string, len(hgArgs)) // 整批成功才采用结果，不在迭代错误时展示部分结论。
	hgOwned := make(map[int]bool, len(hgArgs))     // 旧商城图、旧 IM 仅投影是否为当前上传者。
	hgIMReady := make(map[int]bool, len(hgArgs))   // 不包含路径、会话 ID 或上传者身份。
	for hgRows.Next() {
		var hgID, hgState string
		var hgIsOwned, hgIsIMReady bool
		if hgIM {
			hgErr = hgRows.Scan(&hgID, &hgState, &hgIsOwned, &hgIsIMReady)
		} else if hgOwnerScoped {
			hgErr = hgRows.Scan(&hgID, &hgState, &hgIsOwned)
		} else {
			hgErr = hgRows.Scan(&hgID, &hgState)
		}
		if hgErr != nil {
			return
		}
		if hgIndex, hgFound := hgPositions[hgID]; hgFound {
			if hgState == hgInventoryReferenced || hgState == hgInventoryUnreferenced {
				hgResults[hgIndex] = hgState
			}
			if hgOwnerScoped && hgActor != "" {
				hgOwned[hgIndex] = hgIsOwned
			}
			if hgIM && hgActor != "" && hgIsOwned {
				hgIMReady[hgIndex] = hgIsIMReady
			}
		}
	}
	if hgRows.Err() == nil {
		for hgIndex, hgState := range hgResults {
			hgItems[hgIndex].Reference = hgState
		}
		for hgIndex, hgIsOwned := range hgOwned {
			hgItems[hgIndex].OwnedByMe = hgIsOwned
		}
		for hgIndex, hgIsReady := range hgIMReady {
			hgItems[hgIndex].LegacyIMReady = hgIsReady
		}
	}
}
