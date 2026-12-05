package commerce

import (
	"MLC_GO/internal/events"
	"errors"
)

// ErrHGMissingGovernanceAudit 表明消息无法对应已提交审计，属于无效事件而非瞬时存储故障。
var ErrHGMissingGovernanceAudit = errors.New("商城治理消息没有对应的权威审计")

const (
	HGCategoryCreatedEvent   = "mall.category.created"            // 普通类目新增。
	HGCategoryUpdatedEvent   = "mall.category.updated"            // 类目名称、父节点或图片变更。
	HGCategoryDisabledEvent  = "mall.category.disabled"           // 类目软停用。
	HGAttributeCreatedEvent  = "mall.attribute.created"           // 公共字典定义创建，可含标准值。
	HGAttributeUpdatedEvent  = "mall.attribute.updated"           // 公共定义更新。
	HGAttributeDisabledEvent = "mall.attribute.disabled"          // 公共字典软停用。
	HGAttributeOptionsEvent  = "mall.attribute.option.changed"    // 同事务字典标准值变化。
	HGTemplatePublishedEvent = "mall.category.template.published" // 类目不可变版本发布。
	HGShopCategoriesEvent    = "mall.shop.category.changed"       // 已批准店铺的发布名单变化。
)

// HGGovernanceEvent 通知治理变更；不传字典明文、角色详情或用户资料。
type HGGovernanceEvent struct {
	events.EventMeta
	Action   string `json:"action"`   // 与事件信封及 IAM 审计中的动作相同。
	EntityID string `json:"entityId"` // 类目、属性或店铺稳定业务 ID。
	AuditID  uint64 `json:"auditId"`  // MySQL 同事务审计序号，也是同实体的单调投递水位。
}

// EventName 返回经过业务入口限制的治理动作。
func (e HGGovernanceEvent) EventName() string { return e.Action }

// EventKey 让同实体变更稳定分区，模板发布与类目修改共享同一类目键。
func (e HGGovernanceEvent) EventKey() string { return e.EntityID }

// HGGovernanceTarget 将已知动作约束到既有审计目标类别。
func HGGovernanceTarget(action string) string {
	switch action {
	case HGCategoryCreatedEvent, HGCategoryUpdatedEvent, HGCategoryDisabledEvent, HGTemplatePublishedEvent:
		return "commerce_category"
	case HGAttributeCreatedEvent, HGAttributeUpdatedEvent, HGAttributeDisabledEvent, HGAttributeOptionsEvent:
		return "commerce_attribute"
	case HGShopCategoriesEvent:
		return "mall_merchant"
	default:
		return ""
	}
}
