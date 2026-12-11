package commerce

import (
	"math/big"
	"slices"
	"strconv"
)

// HGAttributeConditions 定义商家表单的显隐与附加必填条件；没有表达式执行器。
type HGAttributeConditions struct {
	VisibleWhen  *HGAttributePredicate `json:"visibleWhen,omitempty"`  // 不满足时不接受该字段值。
	RequiredWhen *HGAttributePredicate `json:"requiredWhen,omitempty"` // 可见时在基础必填规则上附加必填。
}

// HGAttributePredicate 是有界条件 AST；逻辑节点嵌套，原子节点只引用稳定属性 ID。
type HGAttributePredicate struct {
	AttributeID string                 `json:"attributeId,omitempty"` // 本模板中的其它属性 ID；逻辑节点为空。
	Operator    string                 `json:"operator"`              // eq、neq、in、not_in、contains、gt、gte、lt、lte、and、or。
	Value       string                 `json:"value,omitempty"`       // 单值比较操作数，类型与源属性一致。
	Values      []string               `json:"values,omitempty"`      // in/not_in 取 1–20 个比较值。
	Children    []HGAttributePredicate `json:"children,omitempty"`    // and/or 取 2–8 个子谓词，深度最多4。
}

func hgConditionNumber(a HGAttributeDefinition, value string) (*big.Rat, bool) {
	if a.DataType == "" && a.InputType == "number" {
		return hgAttributeNumber("decimal", "", value)
	}
	return hgAttributeNumber(a.DataType, a.UnitDimension, value)
}

// hgCheckAttributeConditions 同时验证类型引用、预算及依赖 DAG，定位无法编译的条件字段。
func hgCheckAttributeConditions(attributes []HGAttributeDefinition) error {
	defs := make(map[string]HGAttributeDefinition, len(attributes))
	deps := make(map[string][]string)
	for _, a := range attributes {
		defs[a.ID] = a
	}
	remaining := 160 // 整个模板的条件节点上限。
	var validate func(string, *HGAttributePredicate, int) bool
	validate = func(owner string, node *HGAttributePredicate, depth int) bool {
		if node == nil {
			return true
		}
		remaining--
		if depth > 4 || remaining < 0 {
			return false
		}
		switch node.Operator {
		case "and", "or":
			if node.AttributeID != "" || node.Value != "" || len(node.Values) > 0 || len(node.Children) < 2 || len(node.Children) > 8 {
				return false
			}
			for i := range node.Children {
				if !validate(owner, &node.Children[i], depth+1) {
					return false
				}
			}
			return true
		}
		a, ok := defs[node.AttributeID]
		if !ok || node.AttributeID == owner || len(node.Children) != 0 || a.DataType == "media" || a.DataType == "object" {
			return false
		}
		deps[owner] = append(deps[owner], a.ID)
		validValue := func(value string) bool {
			_, valid := a.hgLabel(value)
			return valid
		}
		switch node.Operator {
		case "eq", "neq", "contains":
			return len(node.Values) == 0 && validValue(node.Value)
		case "in", "not_in":
			if len(node.Values) < 1 || len(node.Values) > hgMaxTemplateValues || node.Value != "" {
				return false
			}
			for _, value := range node.Values {
				if !validValue(value) {
					return false
				}
			}
			return true
		case "gt", "gte", "lt", "lte":
			_, ok := hgConditionNumber(a, node.Value)
			return ok && len(node.Values) == 0
		default:
			return false
		}
	}
	for _, a := range attributes {
		if a.Conditions != nil && (a.Forced || !validate(a.ID, a.Conditions.VisibleWhen, 1) || !validate(a.ID, a.Conditions.RequiredWhen, 1)) {
			return hgTemplateIssue(a.ID, "hgConditionsText", "条件规则引用了不可用的属性或值，或超过条件预算；强制合规项不能配置条件。")
		}
	}
	colors := make(map[string]uint8, len(attributes))
	var visit func(string) bool
	visit = func(id string) bool {
		if colors[id] != 0 {
			return colors[id] == 2
		}
		colors[id] = 1
		for _, dep := range deps[id] {
			if !visit(dep) {
				return false
			}
		}
		colors[id] = 2
		return true
	}
	for _, a := range attributes {
		if !visit(a.ID) {
			return hgTemplateIssue(a.ID, "hgConditionsText", "属性条件不能循环依赖，请检查显隐及必填规则。")
		}
	}
	return nil
}

type hgAttributeActivation struct {
	visible  bool // false 时隐藏值不得参与另一个字段的规则。
	required bool // 可见字段是否实际必填。
}

// hgAttributesActive 在商品级聚合值上计算条件。空源值不触发含否定的比较，避免未填时误判。
func hgAttributesActive(defs map[string]HGAttributeDefinition, values map[string][]string) map[string]hgAttributeActivation {
	result := make(map[string]hgAttributeActivation, len(defs))
	visiting := make(map[string]bool, len(defs))
	var active func(string) hgAttributeActivation
	var eval func(*HGAttributePredicate) bool
	eval = func(n *HGAttributePredicate) bool {
		switch n.Operator {
		case "and", "or":
			want := n.Operator == "and"
			for i := range n.Children {
				if eval(&n.Children[i]) != want {
					return !want
				}
			}
			return want
		}
		selected := values[n.AttributeID]
		if len(selected) == 0 || !active(n.AttributeID).visible {
			return false
		}
		a := defs[n.AttributeID]
		equal := func(left, right string) bool {
			if num, ok := hgConditionNumber(a, left); ok {
				if target, ok := hgConditionNumber(a, right); ok {
					return num.Cmp(target) == 0
				}
			}
			return left == right
		}
		switch n.Operator {
		case "eq", "contains", "neq":
			has := slices.ContainsFunc(selected, func(value string) bool { return equal(value, n.Value) })
			return has != (n.Operator == "neq")
		case "in", "not_in":
			has := slices.ContainsFunc(selected, func(value string) bool {
				return slices.ContainsFunc(n.Values, func(candidate string) bool { return equal(value, candidate) })
			})
			return has != (n.Operator == "not_in")
		}
		right, ok := hgConditionNumber(a, n.Value)
		if !ok {
			return false
		}
		for _, value := range selected {
			left, ok := hgConditionNumber(a, value)
			if !ok {
				continue
			}
			cmp := left.Cmp(right)
			if (n.Operator == "gt" && cmp > 0) || (n.Operator == "gte" && cmp >= 0) ||
				(n.Operator == "lt" && cmp < 0) || (n.Operator == "lte" && cmp <= 0) {
				return true
			}
		}
		return false
	}
	active = func(id string) hgAttributeActivation {
		if state, found := result[id]; found {
			return state
		}
		a, found := defs[id]
		if !found || visiting[id] {
			return hgAttributeActivation{}
		}
		visiting[id] = true
		state := hgAttributeActivation{visible: true, required: a.Required}
		if a.Conditions != nil {
			state.visible = a.Conditions.VisibleWhen == nil || eval(a.Conditions.VisibleWhen)
			state.required = state.visible && (state.required || (a.Conditions.RequiredWhen != nil && eval(a.Conditions.RequiredWhen)))
		}
		delete(visiting, id)
		result[id] = state
		return state
	}
	for id := range defs {
		active(id)
	}
	return result
}

func hgAttributeBound(a HGAttributeDefinition, value float64) (*big.Rat, bool) {
	raw := strconv.FormatFloat(value, 'f', -1, 64)
	if a.DataType == "measurement" {
		raw += " " + a.Unit // 运维最小/最大值使用模板当前显示单位。
	}
	return hgConditionNumber(a, raw)
}
