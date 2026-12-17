package commerce

import (
	commerceevents "MLC_GO/internal/events/commerce"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/go-sql-driver/mysql"
)

// HGRepository 使用共享 MySQL 连接池；写操作在同一短事务内验证身份、版本和状态。
type HGRepository struct {
	db            *sql.DB            // 业务权威数据及投影共用的连接池。
	catalogOutbox *outbox.Repository // 可选领域事件投递；为空时仍同步更新读模型。
}

// HGNewRepository 创建生产 CNY 商品仓储；不访问 debug 沙箱表或旧币商品。
func HGNewRepository(db *sql.DB) *HGRepository { return &HGRepository{db: db} }

func hgDBError(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return ErrHGConflict
	}
	return err
}

func hgIsDuplicate(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

func (r *HGRepository) hgMerchant(ctx context.Context, tx *sql.Tx, user string) (string, error) {
	var merchant string
	err := tx.QueryRowContext(ctx, q.HGCommerceMerchantLockSQL, user).Scan(&merchant)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrHGForbidden
	}
	return merchant, err
}

// HGCategories 仅允许已核准商家读取动态普通叶子类目，受监管类目不参与当前发布。
func (r *HGRepository) HGCategories(ctx context.Context, user string) ([]HGCategory, error) {
	var merchant string
	if err := r.db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&merchant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrHGMerchantRequired
		}
		return nil, err
	}
	return r.hgListCategories(ctx, q.HGCommerceCategorySQL, merchant)
}

// HGAdminCategories 读取启用的普通父子类目；调用方必须先通过审核权限校验。
func (r *HGRepository) HGAdminCategories(ctx context.Context, parentID string) ([]HGCategory, error) {
	if parentID != "" {
		return r.hgListCategories(ctx, q.HGCommerceChildCategorySQL, parentID)
	}
	return r.hgListCategories(ctx, q.HGCommerceAdminCategorySQL)
}

// HGPublicCategories 向已登录买家只展示启用普通类目的根节点或直属子节点，不公开管理能力。
func (r *HGRepository) HGPublicCategories(ctx context.Context, parentID string) ([]HGCategory, error) {
	if parentID != "" {
		if parentID != hgMallCoinParentCategoryID {
			return r.hgListCategories(ctx, q.HGCommerceChildCategorySQL, parentID)
		}
		var depth uint8
		err := r.db.QueryRowContext(ctx, q.HGCommercePublicVirtualParentSQL, parentID).Scan(&depth)
		if errors.Is(err, sql.ErrNoRows) {
			return []HGCategory{}, nil // 父类目不存在或已停用时不暴露虚拟入口。
		}
		if err != nil {
			return nil, err
		}
		items, err := r.hgListCategories(ctx, q.HGCommerceChildCategorySQL, parentID)
		if err != nil {
			return nil, err
		}
		if depth >= 3 {
			return items, nil
		}
		// 与真实类目 ID 冲突或达到接口 200 项上限时不伪装成可下钻的商品类目。
		if len(items) >= 200 {
			return nil, ErrHGConflict
		}
		for _, item := range items {
			if item.ID == hgMallCoinCategoryID {
				return nil, ErrHGConflict
			}
		}
		return append(items, HGCategory{
			ID: hgMallCoinCategoryID, ParentID: parentID, Name: "M币商品",
			Depth: depth + 1, CatalogType: "MLC_COIN",
		}), nil
	}
	return r.hgListCategories(ctx, q.HGCommerceRootCategorySQL)
}

func (r *HGRepository) hgListCategories(ctx context.Context, query string, args ...any) ([]HGCategory, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGCategory, 0, 20)
	for rows.Next() {
		var parent sql.NullString
		var item HGCategory
		if err = rows.Scan(&item.ID, &item.Name, &parent, &item.Depth, &item.ImageURL); err != nil {
			return nil, err
		}
		if parent.Valid {
			item.ParentID = parent.String
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// HGCreateCategory 在父类目行锁下检查历史商品引用，不允许把有商品的叶子变成父节点。
func (r *HGRepository) HGCreateCategory(ctx context.Context, user string, request HGCategoryRequest) (HGCategory, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return HGCategory{}, err
	}
	defer tx.Rollback()
	depth := uint8(1)
	var parent any
	if request.ParentID != "" {
		id, parseErr := hgCategoryID(request.ParentID)
		if parseErr != nil {
			return HGCategory{}, parseErr
		}
		var parentDepth uint8
		var regulated bool
		if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryParentSQL, id).Scan(&parentDepth, &regulated); err != nil {
			return HGCategory{}, err
		}
		if regulated && !request.Regulated {
			return HGCategory{}, ErrHGCategoryParentInvalid
		}
		if parentDepth >= hgMaxCategoryDepth {
			return HGCategory{}, ErrHGCategoryParentInvalid
		}
		depth = parentDepth + 1
		parent = id
	}
	_, err = tx.ExecContext(ctx, q.HGCommerceCategoryInsertSQL, request.CategoryID, parent, depth, request.Name, request.Regulated, request.ImageURL)
	if err != nil {
		if hgIsDuplicate(err) {
			return hgReplayCategory(ctx, tx, request, depth)
		}
		return HGCategory{}, hgDBError(err)
	}
	if request.ParentID != "" {
		if err = hgEnsureCategoryCanGainChild(ctx, tx, request.ParentID); err != nil {
			return HGCategory{}, err
		}
		if _, err = tx.ExecContext(ctx, q.HGCommerceCategoryInheritPublishSQL, request.ParentID, request.CategoryID); err != nil {
			return HGCategory{}, err
		}
	}
	if request.ImageURL != "" {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCategoryMediaBindSQL, request.CategoryID, request.ImageURL, request.ImageURL, user)); err != nil {
			if errors.Is(err, ErrHGConflict) {
				return HGCategory{}, ErrHGCategoryImageInvalid
			}
			return HGCategory{}, err
		}
	}
	if err = r.hgCommerceAdminAudit(ctx, tx, user, commerceevents.HGCategoryCreatedEvent, request.CategoryID,
		map[string]any{"name": request.Name, "parentId": request.ParentID, "depth": depth, "regulated": request.Regulated, "hasImage": request.ImageURL != ""}); err != nil {
		return HGCategory{}, err
	}
	if err = tx.Commit(); err != nil {
		return HGCategory{}, err
	}
	return HGCategory{ID: request.CategoryID, ParentID: request.ParentID, Name: request.Name, Depth: depth, ImageURL: request.ImageURL}, nil
}

// hgReplayCategory 将完全相同的 categoryId 创建请求视为重试；任何正文差异都禁止覆盖已有类目。
func hgReplayCategory(ctx context.Context, tx *sql.Tx, request HGCategoryRequest, depth uint8) (HGCategory, error) {
	var parent sql.NullString
	var stored HGCategory
	var regulated bool
	var status uint8
	err := tx.QueryRowContext(ctx, q.HGCommerceCategoryReplaySQL, request.CategoryID).Scan(&parent, &stored.Depth, &stored.Name, &regulated, &stored.ImageURL, &status)
	if err != nil {
		return HGCategory{}, err
	}
	stored.ID = request.CategoryID
	parentID := ""
	if parent.Valid {
		parentID = parent.String
	}
	stored.ParentID = parentID
	if status != 1 || parentID != request.ParentID || stored.Depth != depth || stored.Name != request.Name || regulated != request.Regulated || stored.ImageURL != request.ImageURL {
		return HGCategory{}, ErrHGCategoryIDConflict
	}
	if err = tx.Commit(); err != nil {
		return HGCategory{}, err
	}
	return stored, nil
}

// HGDeleteCategory 串行化类目校验与商品创建；仅将安全叶子类目标记为禁用。
func (r *HGRepository) HGDeleteCategory(ctx context.Context, actor, categoryID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var lockedID string
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryDeleteLockSQL, categoryID).Scan(&lockedID); err != nil {
		return err
	}
	var hasChild, hasProduct bool
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryChildExistsSQL, categoryID).Scan(&hasChild); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryProductExistsSQL, categoryID).Scan(&hasProduct); err != nil {
		return err
	}
	if hasChild || hasProduct {
		return ErrHGCategoryDeleteConflict
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCategoryDisableSQL, categoryID)); err != nil {
		return err
	}
	if err = r.hgCommerceAdminAudit(ctx, tx, actor, commerceevents.HGCategoryDisabledEvent, categoryID, map[string]any{"enabled": false}); err != nil {
		return err
	}
	return tx.Commit()
}

// HGEditCategory 允许原位编辑父类目名称/图片；叶子类目无商品时可修改主键并同步有界图片关联。
func (r *HGRepository) HGEditCategory(ctx context.Context, user, originalID string, request HGCategoryEditRequest) (HGCategory, error) {
	// 等待新父节点的锁后必须重读商品引用，不能使用等待前旧快照。
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HGCategory{}, err
	}
	defer tx.Rollback()
	var oldParent sql.NullString
	var oldDepth uint8
	var oldName string
	var regulated bool
	var oldImageURL string
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryEditLockSQL, originalID).Scan(&oldParent, &oldDepth, &oldName, &regulated, &oldImageURL); err != nil {
		return HGCategory{}, err
	}
	var hasChild bool
	if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryAnyChildSQL, originalID).Scan(&hasChild); err != nil {
		return HGCategory{}, err
	}
	// 有子类目时仅允许原位更新名称/图片；改 ID 或上级会破坏子节点的引用与深度。
	if hasChild && (request.CategoryID != originalID || request.ParentID != oldParent.String) {
		return HGCategory{}, ErrHGCategoryEditConflict
	}
	if request.CategoryID != originalID {
		var hasProduct bool
		if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryProductExistsSQL, originalID).Scan(&hasProduct); err != nil {
			return HGCategory{}, err
		}
		if hasProduct {
			return HGCategory{}, ErrHGCategoryIDEditConflict
		}
	}
	depth := uint8(1)
	var parent any
	if request.ParentID != "" {
		if request.ParentID == originalID || request.ParentID == request.CategoryID {
			return HGCategory{}, ErrHGCategoryParentInvalid
		}
		var parentDepth uint8
		var parentRegulated bool
		if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryParentSQL, request.ParentID).Scan(&parentDepth, &parentRegulated); err != nil {
			return HGCategory{}, err
		}
		if parentDepth >= hgMaxCategoryDepth || (parentRegulated && !regulated) {
			return HGCategory{}, ErrHGCategoryParentInvalid
		}
		depth = parentDepth + 1
		parent = request.ParentID
		if request.ParentID != oldParent.String {
			if err = hgEnsureCategoryCanGainChild(ctx, tx, request.ParentID); err != nil {
				return HGCategory{}, err
			}
			var navMismatch bool
			if err = tx.QueryRowContext(ctx, q.HGCommerceCategoryNavigationMismatchSQL, originalID, request.ParentID).Scan(&navMismatch); err != nil {
				return HGCategory{}, err
			}
			if navMismatch {
				return HGCategory{}, ErrHGCategoryParentInvalid
			}
		}
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCategoryUpdateSQL, request.CategoryID, parent, depth, request.Name, request.ImageURL, originalID)); err != nil {
		if hgIsDuplicate(err) {
			return HGCategory{}, ErrHGCategoryIDConflict
		}
		return HGCategory{}, err
	}
	if request.CategoryID != originalID {
		if _, err = tx.ExecContext(ctx, q.HGCommerceCategoryMediaMoveSQL, request.CategoryID, originalID); err != nil {
			return HGCategory{}, err
		}
	}
	if request.ImageURL != oldImageURL {
		if oldImageURL != "" {
			if _, err = tx.ExecContext(ctx, q.HGCommerceCategoryMediaUnbindSQL, request.CategoryID, oldImageURL); err != nil {
				return HGCategory{}, err
			}
		}
		if request.ImageURL != "" {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCategoryMediaBindSQL, request.CategoryID, request.ImageURL, request.ImageURL, user)); err != nil {
				return HGCategory{}, ErrHGCategoryImageInvalid
			}
		}
	}
	if err = r.hgCommerceAdminAudit(ctx, tx, user, commerceevents.HGCategoryUpdatedEvent, request.CategoryID,
		map[string]any{"previousCategoryId": originalID, "oldParentId": oldParent.String, "oldName": oldName,
			"parentId": request.ParentID, "name": request.Name, "depth": depth, "imageChanged": request.ImageURL != oldImageURL}); err != nil {
		return HGCategory{}, err
	}
	if err = tx.Commit(); err != nil {
		return HGCategory{}, err
	}
	return HGCategory{ID: request.CategoryID, ParentID: request.ParentID, Name: request.Name, Depth: depth, ImageURL: request.ImageURL}, nil
}

func hgValidateCategory(ctx context.Context, tx *sql.Tx, category string) error {
	var exists string
	err := tx.QueryRowContext(ctx, q.HGCommerceCategoryLeafSQL, category).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHGInvalid
	}
	return err
}

func hgValidateShopCategory(ctx context.Context, tx *sql.Tx, shop, category string) error {
	var locked string
	err := tx.QueryRowContext(ctx, q.HGCommerceShopCategoryLockSQL, shop, category).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHGCategoryNotAllowed
	}
	return err
}

// hgValidateLegacyTemplate 禁止旧请求跳过继承规则；创建或换类目还必须满足原有本层准入。
func hgValidateLegacyTemplate(ctx context.Context, tx *sql.Tx, category string, checkLocal bool) error {
	var allowed bool
	if err := tx.QueryRowContext(ctx, q.HGCommerceLegacyTemplateAllowedSQL, category, category, checkLocal, category).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrHGTemplateChanged
	}
	return nil
}

func hgEnsureCategoryCanGainChild(ctx context.Context, tx *sql.Tx, category string) error {
	var used bool
	if err := tx.QueryRowContext(ctx, q.HGCommerceCategoryProductExistsSQL, category).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrHGCategoryParentInvalid
	}
	return nil
}

func hgProductState(row interface{ Scan(...any) error }) (HGProduct, error) {
	var p HGProduct
	err := row.Scan(&p.ID, &p.ProductID, &p.MerchantID, &p.CategoryID, &p.AuditStatus, &p.SaleStatus, &p.Version, &p.DraftVersion, &p.PublishedVersion)
	p.Currency = "CNY"
	p.ProductType = "PHYSICAL"
	return p, err
}

func hgOwnerState(row interface{ Scan(...any) error }, id string) (HGProduct, error) {
	var p HGProduct
	err := row.Scan(&p.MerchantID, &p.CategoryID, &p.AuditStatus, &p.SaleStatus, &p.Version, &p.DraftVersion, &p.PublishedVersion)
	p.ProductID = id
	p.Currency = "CNY"
	p.ProductType = "PHYSICAL"
	if errors.Is(err, sql.ErrNoRows) {
		return HGProduct{}, ErrHGForbidden
	}
	return p, err
}

func hgBindVersionMedia(ctx context.Context, tx *sql.Tx, user, id string, images []string) error {
	for _, url := range images {
		// 已绑定本商品的图片可以继续被本商品的新审核版本引用；不得冒用另一商品或商家的 URL。
		var owned string
		err := tx.QueryRowContext(ctx, q.HGCommerceMediaReuseSQL, url, url, user, id).Scan(&owned)
		if errors.Is(err, sql.ErrNoRows) {
			err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceBindMediaSQL, id, url, url, user))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func hgWriteVersion(ctx context.Context, tx *sql.Tx, user, id string, version uint64, d HGDraftInput) error {
	images, _ := json.Marshal(d.ImageURLs)
	if _, err := tx.ExecContext(ctx, q.HGCommerceCreateVersionSQL, id, version, d.Title, d.Subtitle, d.Description, images); err != nil {
		return hgDBError(err)
	}
	if err := hgBindVersionMedia(ctx, tx, user, id, d.ImageURLs); err != nil {
		return err
	}
	for _, sku := range d.SKUs {
		data, _ := json.Marshal(sku.Specs)
		hash := sha256.Sum256(data)
		if _, err := tx.ExecContext(ctx, q.HGCommerceCreateSKUSQL, util.GenerateBusinessID("CSKU"), id, version, sku.SKUCode, data, hash[:], sku.PriceCent, sku.InitialStock); err != nil {
			return hgDBError(err)
		}
	}
	return nil
}

// HGCreateDraft 串行化同店创建，幂等键、资产绑定、商品版本和 SKU 同一事务提交。
func (r *HGRepository) HGCreateDraft(ctx context.Context, user, requestID string, d HGDraftInput) (HGProduct, error) {
	data, _ := json.Marshal(d)
	hash := sha256.Sum256(data)
	// 模板与创建共享类目锁；取锁后必须读取已发布最新版本，而不是请求初始快照。
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HGProduct{}, err
	}
	defer tx.Rollback()
	merchant, err := r.hgMerchant(ctx, tx, user)
	if err != nil {
		return HGProduct{}, err
	}
	var oldHash []byte
	var existing string
	err = tx.QueryRowContext(ctx, q.HGCommerceCreateReplaySQL, merchant, requestID).Scan(&oldHash, &existing)
	if err == nil {
		if string(oldHash) != string(hash[:]) {
			return HGProduct{}, hgerrors.Wrap(hgerrors.HGCommonIdempotencyConflict, ErrHGConflict)
		}
		_ = tx.Rollback()
		return r.HGDetail(ctx, user, existing, "mine")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return HGProduct{}, err
	}
	if err = hgValidateShopCategory(ctx, tx, merchant, d.CategoryID); err != nil {
		return HGProduct{}, hgDraftCategoryError(err, d.TemplateVersion != 0)
	}
	if d.TemplateVersion == 0 {
		if err = hgValidateLegacyTemplate(ctx, tx, d.CategoryID, true); err != nil {
			return HGProduct{}, err
		}
	}
	id := util.GenerateBusinessID("CPRD")
	if _, err = tx.ExecContext(ctx, q.HGCommerceCreateProductSQL, id, merchant, d.CategoryID); err != nil {
		return HGProduct{}, hgDBError(err)
	}
	if d.TemplateVersion != 0 {
		err = hgWriteStructuredVersion(ctx, tx, user, merchant, id, 1, d, 0)
	} else {
		err = hgWriteVersion(ctx, tx, user, id, 1, d)
	}
	if err != nil {
		return HGProduct{}, err
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceCreateKeySQL, merchant, requestID, hash[:], id); err != nil {
		return HGProduct{}, hgDBError(err)
	}
	if err = r.hgPublishCatalogEvent(ctx, tx, id, 1); err != nil {
		return HGProduct{}, err
	}
	if err = tx.Commit(); err != nil {
		return HGProduct{}, err
	}
	return r.HGDetail(ctx, user, id, "mine")
}

// HGEditDraft 写新版本并保留旧的 publishedVersion，禁止归档或待审版本被覆盖。
func (r *HGRepository) HGEditDraft(ctx context.Context, user, id string, d HGDraftInput) (HGProduct, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HGProduct{}, err
	}
	defer tx.Rollback()
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerLockSQL, id, user), id)
	if err != nil {
		return HGProduct{}, err
	}
	if p.Version != d.ExpectedVersion || p.AuditStatus == "PENDING" || hgFrozenSale(p.SaleStatus) {
		return HGProduct{}, ErrHGConflict
	}
	oldCategory, oldKind, oldTemplate, err := hgReadVersionTemplate(ctx, tx, id, p.DraftVersion, p.CategoryID)
	if err != nil {
		return HGProduct{}, err
	}
	structured := d.TemplateVersion != 0
	// 旧在售 SKU 尚无稳定身份表，禁止在新版中重用其历史编码；已有模板的商品也不接受降级写入。
	if (oldTemplate != 0 && !structured) || (oldTemplate == 0 && structured && p.PublishedVersion != 0) ||
		(!structured && p.PublishedVersion != 0 && d.CategoryID != p.CategoryID) || (oldTemplate != 0 && oldKind != d.ProductType) {
		return HGProduct{}, ErrHGInvalid
	}
	if err = hgValidateShopCategory(ctx, tx, p.MerchantID, d.CategoryID); err != nil {
		return HGProduct{}, hgDraftCategoryError(err, structured)
	}
	if p.DraftVersion == math.MaxUint64 {
		return HGProduct{}, ErrHGConflict
	}
	version := p.DraftVersion + 1
	if structured {
		// 待审类目只属于版本快照，线上类目在审批成功后一起更新。
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceDraftVersionStateSQL, version, id, p.Version)); err == nil {
			var pinnedFrom uint64
			if oldCategory == d.CategoryID && oldTemplate == d.TemplateVersion {
				pinnedFrom = p.DraftVersion
			}
			err = hgWriteStructuredVersion(ctx, tx, user, p.MerchantID, id, version, d, pinnedFrom)
		}
	} else {
		// 旧稿送审仍可使用已保存版本，但不得再用旧协议写一个绕过上级规则的新版本。
		if err = hgValidateLegacyTemplate(ctx, tx, d.CategoryID, oldCategory != d.CategoryID); err != nil {
			return HGProduct{}, err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceProductCategorySQL, d.CategoryID, version, id, p.Version)); err == nil {
			err = hgWriteVersion(ctx, tx, user, id, version, d)
		}
	}
	if err != nil {
		return HGProduct{}, err
	}
	if err = r.hgPublishCatalogEvent(ctx, tx, id, p.Version+1); err != nil {
		return HGProduct{}, err
	}
	if err = tx.Commit(); err != nil {
		return HGProduct{}, err
	}
	return r.HGDetail(ctx, user, id, "mine")
}

// HGSubmit 在商品行锁下重查可发布叶子类目并提交审核；已售商品的公开版本不改变。
func (r *HGRepository) HGSubmit(ctx context.Context, user, id string, version uint64, keys ...string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerLockSQL, id, user), id)
	if err != nil {
		return err
	}
	var key string
	if len(keys) != 0 {
		key = keys[0]
		if key != "" && !hgID(key) {
			return ErrHGInvalid
		}
	}
	if replay, err := hgReadPublicationReceipt(ctx, tx, id, "submit", key, version); replay || err != nil {
		return err
	}
	// 本人同一商品及期望版本的提交重放，在首次成功后返回成功；不同版本仍是冲突。
	if p.AuditStatus == "PENDING" && !hgFrozenSale(p.SaleStatus) && p.Version > 0 && p.Version-1 == version {
		return nil
	}
	// 已驳回版本含审核人记录，不得直接重审；商家先编辑生成新版本。
	if p.Version != version || hgFrozenSale(p.SaleStatus) || p.AuditStatus != "DRAFT" {
		return ErrHGConflict
	}
	category, _, template, err := hgReadVersionTemplate(ctx, tx, id, p.DraftVersion, p.CategoryID)
	if err != nil {
		return err
	}
	if err = hgValidateShopCategory(ctx, tx, p.MerchantID, category); err != nil {
		return hgDraftCategoryError(err, template != 0)
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceDraftStatusSQL, id, version)); err != nil {
		return err
	}
	if err = hgSavePublicationReceipt(ctx, tx, id, "submit", key, version); err != nil {
		return err
	}
	return tx.Commit()
}

// HGReview 先锁商品，再记录审核人及结果；线上版本只在批准时原子切换。
func (r *HGRepository) HGReview(ctx context.Context, user, id string, approve bool, reason string, expected ...uint64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var p HGProduct
	var owner string
	var category string
	err = tx.QueryRowContext(ctx, q.HGCommerceReviewLockSQL, id).Scan(&p.AuditStatus, &p.SaleStatus, &p.Version, &p.DraftVersion, &p.PublishedVersion, &owner, &category)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.ErrNoRows
	}
	if err != nil {
		return err
	}
	if owner == user {
		return ErrHGForbidden
	}
	if p.AuditStatus != "PENDING" || hgFrozenSale(p.SaleStatus) || (len(expected) != 0 && expected[0] != 0 && expected[0] != p.Version) {
		return ErrHGConflict
	}
	category, _, template, err := hgReadVersionTemplate(ctx, tx, id, p.DraftVersion, category)
	if err != nil {
		return err
	}
	if template != 0 && (len(expected) == 0 || expected[0] == 0) {
		return ErrHGConflict
	}
	status := "REJECTED"
	if approve {
		if template != 0 {
			var shop string
			if err = tx.QueryRowContext(ctx, q.HGCommerceMerchantSQL, owner).Scan(&shop); err == nil {
				err = hgValidateShopCategory(ctx, tx, shop, category)
			}
		} else {
			err = hgValidateCategory(ctx, tx, category)
		}
		if err != nil {
			return hgDraftCategoryError(err, template != 0)
		}
		if _, err = tx.ExecContext(ctx, q.HGCommerceInventoryEnsureSQL, id, p.DraftVersion); err != nil {
			return err
		}
		if template != 0 {
			if _, err = tx.ExecContext(ctx, q.HGCommerceOfferEnsureSQL, id, p.DraftVersion); err != nil {
				return err
			}
		}
		status = "APPROVED"
		p.PublishedVersion = p.DraftVersion
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceReviewVersionSQL, user, reason, id, p.DraftVersion)); err != nil {
		return err
	}
	if approve && template != 0 {
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceSetApprovedStateSQL, category, id, p.Version))
	} else {
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceProductStateSQL, status, p.SaleStatus, p.DraftVersion, p.PublishedVersion, id, p.Version))
	}
	if err != nil {
		return err
	}
	if approve && template != 0 {
		if _, err = tx.ExecContext(ctx, q.HGCommerceProjectionRefreshSQL, id); err != nil {
			return err
		}
	}
	if err = r.hgPublishCatalogEvent(ctx, tx, id, p.Version+1); err != nil {
		return err
	}
	return tx.Commit()
}

// HGSetSale 只切换销售状态，不改历史审核与订单快照；未接库存交易时上架仅供浏览。
func (r *HGRepository) HGSetSale(ctx context.Context, user, id string, version uint64, publish bool, keys ...string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerLockSQL, id, user), id)
	if err != nil {
		return err
	}
	operation := "unpublish"
	if publish {
		operation = "publish"
	}
	var key string
	if len(keys) != 0 {
		key = keys[0]
		if key != "" && !hgID(key) {
			return ErrHGInvalid
		}
	}
	if replay, err := hgReadPublicationReceipt(ctx, tx, id, operation, key, version); replay || err != nil {
		return err
	}
	if p.Version != version || hgFrozenSale(p.SaleStatus) {
		return ErrHGConflict
	}
	status := "OFF_SHELF"
	if publish {
		if p.AuditStatus != "APPROVED" || p.PublishedVersion != p.DraftVersion || p.SaleStatus != "OFF_SHELF" {
			return ErrHGConflict
		}
		if err = hgValidateShopCategory(ctx, tx, p.MerchantID, p.CategoryID); err != nil {
			return err
		}
		status = "ON_SHELF"
	} else if p.SaleStatus != "ON_SHELF" {
		return ErrHGConflict
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceProductStateSQL, p.AuditStatus, status, p.DraftVersion, p.PublishedVersion, id, version)); err != nil {
		return err
	}
	if publish {
		if _, err = tx.ExecContext(ctx, q.HGCommerceProjectionRefreshSQL, id); err != nil {
			return err
		}
	}
	if err = r.hgPublishCatalogEvent(ctx, tx, id, p.Version+1); err != nil {
		return err
	}
	if err = hgSavePublicationReceipt(ctx, tx, id, operation, key, version); err != nil {
		return err
	}
	return tx.Commit()
}

// HGArchive 在店铺与商品行锁下归档；待审内容必须先完成裁决，归档后所有写操作拒绝。
func (r *HGRepository) HGArchive(ctx context.Context, user, id string, version uint64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := hgOwnerState(tx.QueryRowContext(ctx, q.HGCommerceOwnerLockSQL, id, user), id)
	if err != nil {
		return err
	}
	if p.Version != version || hgFrozenSale(p.SaleStatus) || p.AuditStatus == "PENDING" {
		return ErrHGConflict
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceProductStateSQL, p.AuditStatus, "DELETED", p.DraftVersion, p.PublishedVersion, id, version)); err != nil {
		return err
	}
	if err = r.hgPublishCatalogEvent(ctx, tx, id, p.Version+1); err != nil {
		return err
	}
	return tx.Commit()
}

func hgScanPage(row interface{ Scan(...any) error }, public, search bool) (HGProduct, error) {
	var p HGProduct
	var images []byte
	var price sql.NullInt64
	fields := []any{&p.ID, &p.ProductID, &p.MerchantID, &p.CategoryID, &p.AuditStatus, &p.SaleStatus, &p.Version, &p.DraftVersion, &p.PublishedVersion, &p.Title, &images, &price, &p.ProductType, &p.TemplateVersion}
	if public {
		fields = append(fields, &p.MaxPriceCent, &p.MinGroupPrice, &p.SKUCount, &p.ShopName)
	}
	if search {
		fields = append(fields, &p.MatchedSKUID)
	}
	err := row.Scan(fields...)
	if err != nil {
		return p, err
	}
	p.Currency = "CNY"
	p.MinPriceCent = price.Int64
	if err = json.Unmarshal(images, &p.ImageURLs); err != nil {
		return p, err
	}
	return p, nil
}

// HGList 每次只查一次有界页，SKU 最低价经 (product_id,content_version,id) 索引，避免逐商品往返。
func (r *HGRepository) HGList(ctx context.Context, user string, cursor uint64, scope, categoryID string) (HGPage, error) {
	query := q.HGCommercePublicPageSQL
	args := []any{cursor}
	if scope == "public" && categoryID != "" {
		query = q.HGCommercePublicCategoryPageSQL
		args = []any{categoryID, cursor}
	}
	if scope == "mine" {
		query = q.HGCommerceMyPageSQL
		args = []any{user, cursor}
	} else if scope == "review" {
		query = q.HGCommerceReviewPageSQL
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return HGPage{}, err
	}
	defer rows.Close()
	items := make([]HGProduct, 0, 21)
	for rows.Next() {
		item, scanErr := hgScanPage(rows, scope == "public", false)
		if scanErr != nil {
			return HGPage{}, scanErr
		}
		if scope == "public" {
			item.AuditStatus = "APPROVED"
			item.DraftVersion = item.PublishedVersion
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return HGPage{}, err
	}
	return hgPage(items), nil
}

// HGDetail 的公开分支仅按已上架商品唯一 ID 读取已发布版本，不暴露待审资料。
func (r *HGRepository) HGDetail(ctx context.Context, user, id, scope string) (HGProduct, error) {
	var p HGProduct
	var err error
	version := uint64(0)
	if scope == "public" {
		p, err = hgProductState(r.db.QueryRowContext(ctx, q.HGCommercePublicOneSQL, id))
		version = p.PublishedVersion
	} else if scope == "mine" {
		p, err = hgOwnerState(r.db.QueryRowContext(ctx, q.HGCommerceOwnerSQL, id, user), id)
		version = p.DraftVersion
	} else {
		p, err = hgProductState(r.db.QueryRowContext(ctx, q.HGCommerceReviewDetailSQL, id))
		version = p.DraftVersion
	}
	if err != nil {
		return HGProduct{}, err
	}
	if scope == "public" {
		p.AuditStatus = "APPROVED"
		p.DraftVersion = p.PublishedVersion
	}
	var images, reason, category string
	var attributes, attributeDisplay, customSpecs []byte
	err = r.db.QueryRowContext(ctx, q.HGCommerceVersionSQL, id, version).Scan(&p.Title, &p.Subtitle, &p.Description, &images, &reason, &category, &p.ProductType, &p.TemplateVersion, &attributes, &attributeDisplay, &customSpecs)
	if err != nil {
		return HGProduct{}, err
	}
	if category != "" {
		p.CategoryID = category
	}
	if len(attributeDisplay) > 0 {
		if err = json.Unmarshal(attributeDisplay, &p.AttributeDisplay); err != nil {
			return HGProduct{}, err
		}
	}
	if scope == "public" {
		p.AttributeDisplay = slices.DeleteFunc(p.AttributeDisplay, func(a HGAttributeDisplay) bool { return a.Hidden })
	}
	if scope == "mine" {
		p.RejectReason = reason
		if len(customSpecs) > 0 {
			if err = json.Unmarshal(customSpecs, &p.CustomSpecs); err != nil {
				return HGProduct{}, err
			}
		}
		if len(attributes) > 0 {
			if err = json.Unmarshal(attributes, &p.Attributes); err != nil {
				return HGProduct{}, err
			}
		}
	}
	if scope == "review" && len(customSpecs) != 0 && p.TemplateVersion != 0 {
		var custom *HGCustomSpecConfig
		if err = json.Unmarshal(customSpecs, &custom); err != nil {
			return HGProduct{}, err
		}
		if custom != nil && len(custom.Values) != 0 {
			template, readErr := hgReadTemplate(ctx, r.db, p.CategoryID, p.ProductType, p.TemplateVersion, false)
			if readErr != nil {
				return HGProduct{}, readErr
			}
			if p.ReviewSpecValues, err = hgSpecValuesForReview(template, custom); err != nil {
				return HGProduct{}, err
			}
		}
	}
	if err = json.Unmarshal([]byte(images), &p.ImageURLs); err != nil {
		return HGProduct{}, err
	}
	if p.TemplateVersion != 0 {
		p.Presentation, err = hgReadProductPresentation(r.db.QueryRowContext(ctx, q.HGCommercePresentationReadSQL, id, version))
		if err != nil {
			return HGProduct{}, err
		}
		if scope == "public" {
			p.Presentation = hgPublicPresentation(p.Presentation)
		}
	}
	rows, err := r.db.QueryContext(ctx, q.HGCommerceSKUsSQL, id, version)
	if err != nil {
		return HGProduct{}, err
	}
	defer rows.Close()
	p.SKUs = make([]HGSKU, 0, 4)
	for rows.Next() {
		var sku HGSKU
		var specs, pairs []byte
		if err = rows.Scan(&sku.SKUID, &sku.SKUCode, &specs, &sku.PriceCent, &sku.InitialStock, &pairs, &sku.GroupPriceCent, &sku.ImageURL, &sku.MembershipPlanID, &sku.MembershipPlanVersion, &sku.StockKnown); err != nil {
			return HGProduct{}, err
		}
		if err = json.Unmarshal(specs, &sku.Specs); err != nil {
			return HGProduct{}, err
		}
		if len(pairs) > 0 {
			if err = json.Unmarshal(pairs, &sku.SpecPairs); err != nil {
				return HGProduct{}, err
			}
		}
		if scope == "public" {
			sku.InitialStock, sku.StockKnown = 0, false
			sku.MembershipPlanID, sku.MembershipPlanVersion = "", 0
		}
		p.SKUs = append(p.SKUs, sku)
	}
	if err = rows.Err(); err != nil {
		return HGProduct{}, err
	}
	if len(p.SKUs) > hgMaxSKUs {
		return HGProduct{}, ErrHGConflict
	}
	for _, sku := range p.SKUs {
		if p.MinPriceCent == 0 || sku.PriceCent < p.MinPriceCent {
			p.MinPriceCent = sku.PriceCent
		}
	}
	return p, nil
}
