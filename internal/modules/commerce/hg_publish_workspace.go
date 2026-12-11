package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
)

// HGPublishWorkspace 是商家工作台的可覆盖输入；只有正式保存商品时才进行完整业务校验。
type HGPublishWorkspace struct {
	Revision    uint32                     `json:"revision"`    // 已保存修订号；0 代表尚无本店工作稿。
	BaseVersion uint64                     `json:"baseVersion"` // 编辑基础商品写版本；新建为 0。
	Sections    map[string]json.RawMessage `json:"sections"`    // 按段保存的版本化编辑输入；清空后为空对象。
}

// HGPublishWorkspaceWrite 在一个修订号上完整替换指定段，支持单段请求和工作台合并批次。
type HGPublishWorkspaceWrite struct {
	ExpectedRevision uint32                     `json:"expectedRevision"`   // 客户端最后读取的修订号，首次 0。
	BaseVersion      uint64                     `json:"baseVersion"`        // 当前编辑来源版本，防止过期页面写入。
	Section          string                     `json:"section"`            // 单段写入使用的分段编码；与 sections 互斥。
	Data             json.RawMessage            `json:"data"`               // 单段完整 JSON 对象；不参与购买和发布。
	Sections         map[string]json.RawMessage `json:"sections,omitempty"` // 同批编辑的完整分段，全部在一个修订号原子提交。
	Clear            bool                       `json:"clear,omitempty"`    // 显式清空同一修订号；成功后防止旧页面重放。
}

const hgWorkspaceMaxBytes = 512 << 10 // 限制单个请求及合并后的 JSON 总体积。

func hgWorkspaceChanges(req HGPublishWorkspaceWrite) (map[string]json.RawMessage, error) {
	changes := req.Sections
	single := req.Section != "" || len(req.Data) != 0
	if req.Clear {
		if single || len(changes) != 0 {
			return nil, ErrHGInvalid
		}
		return nil, nil
	}
	if single {
		if len(changes) != 0 {
			return nil, ErrHGInvalid
		}
		changes = map[string]json.RawMessage{req.Section: req.Data}
	}
	if len(changes) == 0 || len(changes) > 8 || (changes["form"] != nil && len(changes) != 1) {
		return nil, ErrHGInvalid
	}
	var total int
	for section, data := range changes {
		switch section {
		case "form", "category", "basic", "media", "attributes", "skus", "description", "delivery", "review":
		default:
			return nil, ErrHGInvalid
		}
		total += len(data)
		var object map[string]json.RawMessage
		if total > hgWorkspaceMaxBytes || json.Unmarshal(data, &object) != nil || object == nil {
			return nil, ErrHGInvalid
		}
	}
	return changes, nil
}

func hgWorkspaceScope(ctx context.Context, db hgTemplateQuerier, query, user, product string) (string, uint64, error) {
	if product == "" {
		var merchant string
		err := db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&merchant)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrHGMerchantRequired
		}
		return merchant, 0, err
	}
	if !hgID(product) {
		return "", 0, ErrHGInvalid
	}
	p, err := hgOwnerState(db.QueryRowContext(ctx, query, product, user), product)
	if err == nil && (p.AuditStatus == "PENDING" || hgFrozenSale(p.SaleStatus)) {
		err = ErrHGConflict
	}
	return p.MerchantID, p.Version, err
}

func hgReadWorkspace(ctx context.Context, db hgTemplateQuerier, merchant, product string) (HGPublishWorkspace, error) {
	result := HGPublishWorkspace{Sections: make(map[string]json.RawMessage)}
	var raw []byte
	err := db.QueryRowContext(ctx, q.HGCommerceWorkspaceReadSQL, merchant, product).Scan(&result.Revision, &result.BaseVersion, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	return result, json.Unmarshal(raw, &result.Sections)
}

// HGPublishWorkspace 只读取本人商家槽和可编辑商品；不会改动商品快照。
func (s *HGService) HGPublishWorkspace(ctx context.Context, user, product string) (HGPublishWorkspace, error) {
	merchant, _, err := hgWorkspaceScope(ctx, s.repo.db, q.HGCommerceOwnerSQL, user, product)
	if err != nil {
		return HGPublishWorkspace{}, err
	}
	return hgReadWorkspace(ctx, s.repo.db, merchant, product)
}

// HGWritePublishWorkspace 只写工作稿。与正式编辑共用商品归属和版本检查，避免上传／网络 I/O 进入事务。
func (s *HGService) HGWritePublishWorkspace(ctx context.Context, user, product string, req HGPublishWorkspaceWrite) (HGPublishWorkspace, error) {
	if req.ExpectedRevision == math.MaxUint32 {
		return HGPublishWorkspace{}, ErrHGConflict
	}
	changes, err := hgWorkspaceChanges(req)
	if err != nil {
		return HGPublishWorkspace{}, err
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HGPublishWorkspace{}, err
	}
	defer tx.Rollback()
	merchant, version, err := hgWorkspaceScope(ctx, tx, q.HGCommerceOwnerLockSQL, user, product)
	if err != nil {
		return HGPublishWorkspace{}, err
	}
	if !req.Clear && req.BaseVersion != version {
		return HGPublishWorkspace{}, ErrHGConflict
	}
	if req.Clear {
		if req.ExpectedRevision == 0 {
			return HGPublishWorkspace{Sections: make(map[string]json.RawMessage)}, nil
		}
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceWorkspaceClearSQL, merchant, product, req.ExpectedRevision))
	} else {
		current, readErr := hgReadWorkspace(ctx, tx, merchant, product)
		if readErr != nil {
			return HGPublishWorkspace{}, readErr
		}
		if current.Revision != req.ExpectedRevision {
			return HGPublishWorkspace{}, ErrHGConflict
		}
		if current.BaseVersion != version || changes["form"] != nil {
			current.Sections = make(map[string]json.RawMessage)
		}
		if changes["category"] != nil && changes["basic"] != nil && changes["media"] != nil && changes["attributes"] != nil &&
			changes["skus"] != nil && changes["description"] != nil && changes["delivery"] != nil {
			delete(current.Sections, "form") // 完整迁移到分段格式；旧表单不重复占用存储空间。
		}
		for section, data := range changes {
			current.Sections[section] = data // 数组与对象整体替换，不保留旧子键。
		}
		raw, marshalErr := json.Marshal(current.Sections)
		if marshalErr != nil || len(raw) > hgWorkspaceMaxBytes {
			return HGPublishWorkspace{}, ErrHGInvalid
		}
		if req.ExpectedRevision == 0 {
			_, err = tx.ExecContext(ctx, q.HGCommerceWorkspaceCreateSQL, merchant, product, version, string(raw))
			err = hgDBError(err)
		} else {
			err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceWorkspaceWriteSQL, string(raw), version, merchant, product, req.ExpectedRevision))
		}
	}
	if err != nil {
		return HGPublishWorkspace{}, err
	}
	return HGPublishWorkspace{Revision: req.ExpectedRevision + 1, BaseVersion: version}, tx.Commit()
}

// HGComposeWorkspace 使用独立的新建权限，不能借该路由操作已有商品。
func (h *HGHandler) HGComposeWorkspace(w http.ResponseWriter, r *http.Request) {
	h.hgPublishWorkspace(w, r, "")
}

// HGEditWorkspace 使用商品更新权限，目标商品必须属于当前已批准店铺。
func (h *HGHandler) HGEditWorkspace(w http.ResponseWriter, r *http.Request) {
	product := r.URL.Query().Get("productId")
	if !hgID(product) {
		hgError(w, r, ErrHGInvalid)
		return
	}
	h.hgPublishWorkspace(w, r, product)
}

func (h *HGHandler) hgPublishWorkspace(w http.ResponseWriter, r *http.Request, product string) {
	user, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if r.Method == http.MethodGet {
		result, err := h.service.HGPublishWorkspace(ctx, user, product)
		hgCommerceResult(w, r, result, err)
		return
	}
	var req HGPublishWorkspaceWrite
	if !hgDecodeLimit(w, r, &req, 520<<10) {
		return
	}
	result, err := h.service.HGWritePublishWorkspace(ctx, user, product, req)
	hgCommerceResult(w, r, result, err)
}
