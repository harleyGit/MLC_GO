package commerce

import (
	"encoding/json"
	"math/big"
	"regexp"
	"strings"
	"time"
)

type hgUnitSpec struct {
	dimension string // 同量纲单位才能比较；与属性库协议一致。
	scale     string // 到基础单位的精确倍率，用有理数表示，不用浮点近似。
}

var hgAttributeUnits = map[string]hgUnitSpec{
	"mm": {"length", "1"}, "cm": {"length", "10"}, "m": {"length", "1000"}, "inch": {"length", "25.4"},
	"g": {"mass", "1"}, "kg": {"mass", "1000"},
	"mL": {"volume", "1"}, "L": {"volume", "1000"},
	"hour": {"duration", "1"}, "day": {"duration", "24"},
	"W": {"power", "1"}, "kW": {"power", "1000"},
	"mAh": {"electric_charge", "1"}, "Ah": {"electric_charge", "1000"},
	"B": {"storage", "1"}, "MB": {"storage", "1000000"}, "GB": {"storage", "1000000000"}, "TB": {"storage", "1000000000000"},
	"MiB": {"storage", "1048576"}, "GiB": {"storage", "1073741824"}, "TiB": {"storage", "1099511627776"},
}

var hgAttributeDecimal = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,14})(\.[0-9]{1,8})?$`)
var hgAttributeHex = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
var hgAttributeCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func hgEnumAttribute(kind string) bool { return kind == "enum" || kind == "reference" }

func hgCompatibleAttributeUnit(dimension, unit string) bool {
	spec, ok := hgAttributeUnits[unit]
	return ok && spec.dimension == dimension
}

// hgAttributeNumber 返回基准单位下的精确值；计量协议使用「十进制数 单位」。
func hgAttributeNumber(kind, dimension, value string) (*big.Rat, bool) {
	number, unit, hasUnit := strings.Cut(value, " ")
	if !hgAttributeDecimal.MatchString(number) || (kind == "integer" && strings.Contains(number, ".")) {
		return nil, false
	}
	out, ok := new(big.Rat).SetString(number)
	if !ok {
		return nil, false
	}
	if kind == "measurement" {
		if !hasUnit || !hgCompatibleAttributeUnit(dimension, unit) || out.Sign() < 0 {
			return nil, false
		}
		scale, _ := new(big.Rat).SetString(hgAttributeUnits[unit].scale)
		return out.Mul(out, scale), true
	}
	return out, !hasUnit && (kind == "integer" || kind == "decimal")
}

// hgTypedAttributeValue 校验公共默认值及已编译的非枚举商品值；媒体另外核验本商品的授权绑定。
func hgTypedAttributeValue(kind, dimension, value string, maxLength int, defaultValue bool) bool {
	switch kind {
	case "string":
		return value != "" && hgLongText(value, maxLength)
	case "integer", "decimal", "measurement":
		_, ok := hgAttributeNumber(kind, dimension, value)
		return ok
	case "boolean":
		return value == "true" || value == "false"
	case "date":
		parsed, err := time.Parse(time.DateOnly, value)
		return err == nil && parsed.Year() > 0 && parsed.Format(time.DateOnly) == value
	case "media":
		return !defaultValue && hgText(value, 1024, true)
	case "object":
		if !hgLongText(value, min(maxLength, 512)) || !strings.HasPrefix(value, "{") {
			return false
		}
		var obj map[string]json.RawMessage
		return json.Unmarshal([]byte(value), &obj) == nil && len(obj) > 0 && len(obj) <= 16
	default:
		return false // 枚举由显式选项集合校验，不走自由输入。
	}
}
