package module

import (
	"MLC_GO/internal/modules/iam"
	q "MLC_GO/internal/pkg/mysql/queries"
	permissions "MLC_GO/internal/pkg/permission"
	"context"
	"database/sql"
	"errors"
)

// hgCommerceAuthorizer 区分平台审核与店铺操作；商家只能使用服务端确定的本店作用域。
type hgCommerceAuthorizer struct {
	db       *sql.DB                // mall_merchant 的权威连接池。
	iam      *iam.HGService         // IAM 范围授权及既有商家资格装配。
	platform *iam.HGAssetAuthorizer // 平台审核仍必须是活动管理员。
}

func (a hgCommerceAuthorizer) HasAssetPermission(ctx context.Context, user, code string) (bool, error) {
	switch permissions.HGPermission(code) {
	case permissions.HGMallProductCreate, permissions.HGMallProductUpdate, permissions.HGMallProductPublish,
		permissions.HGMallOrderRead, permissions.HGMallOrderShip, permissions.HGSimTradeAfterSaleReview:
		var shop string
		if err := a.db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&shop); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		resource := iam.HGResource{ScopeType: "shop", ScopeID: shop, OwnerID: user, RequireOwner: true}
		decision, err := a.iam.Authorize(ctx, user, code, resource)
		if err != nil || decision.Allowed {
			return decision.Allowed, err
		}
		// 沿用旧商城入驻后的幂等角色装配，只会为已获批本人建立首次商家绑定，不会恢复撤销的绑定。
		if err = a.iam.EnsureMerchant(ctx, user, shop); err != nil {
			return false, err
		}
		decision, err = a.iam.Authorize(ctx, user, code, resource)
		return decision.Allowed, err
	default:
		return a.platform.HasAssetPermission(ctx, user, code)
	}
}
