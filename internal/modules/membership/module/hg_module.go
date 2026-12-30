package module

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	hgroot "MLC_GO/internal/handler"
	"MLC_GO/internal/modules/membership/handler"
	"MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/modules/membership/service"
	hgconfig "MLC_GO/internal/pkg/config"
	hgrouter "MLC_GO/internal/pkg/hg_router"
)

type hgModule struct {
	handler *handler.HGHandler // 挂载在会员基础路径的本人业务 Handler。
}

func (m *hgModule) Name() string          { return "membership" }
func (m *hgModule) BasePath() string      { return hgrouter.HGMembershipModuleBasePath }
func (m *hgModule) Handler() http.Handler { return hgrouter.HGNewMembershipRouteGroup(m.handler) }

// HGRegister 校验会员基础配置后挂载本人 API，调用方确保网关已启用。
func HGRegister(db *sql.DB, topic string, buyer service.HGTradeBuyer) error {
	if !hgconfig.HGMembershipEnabled() {
		return errors.New("会员模块只允许显式启用的 debug 环境")
	}
	zone, err := hgconfig.HGMembershipZone()
	if err != nil {
		return err
	}
	repo := repository.HGNewRepository(db, topic)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := repository.HGCheckSchemaVersion(ctx, db); err != nil {
		return err
	}
	if _, err := repo.HGLevels(ctx); err != nil {
		return err
	}
	hgroot.RegisterModule(&hgModule{handler: handler.HGNewHandler(repo, zone).HGWithSubscription(service.HGNewSubscriptionService(db, topic), buyer)})
	return nil
}
