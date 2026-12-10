package permissioncatalog

import (
	HGPermissionPackage "MLC_GO/internal/pkg/permission"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// HGLegacyPickerLimit 是旧角色权限选择器可接受的目录总量；新增记录不能让其拒绝返回。
const HGLegacyPickerLimit = 200

const (
	hgCodeLimit        = 128
	hgExampleLimit     = 512
	hgDescriptionLimit = 255
	hgSearchLimit      = 128
	hgPageDefault      = 20
	hgPageMax          = 50
)

var (
	ErrHGInvalid   = errors.New("权限目录参数无效")
	ErrHGNotFound  = errors.New("权限不存在")
	ErrHGDuplicate = errors.New("权限编码已存在")
	ErrHGStale     = errors.New("权限已更新，请刷新后重试")
	ErrHGInUse     = errors.New("权限仍被角色或绑定引用，不能删除")
	ErrHGProtected = errors.New("系统权限不能删除")
	ErrHGCapacity  = errors.New("权限目录已达旧角色选择器的容量上限")
)

var hgCustomCode = regexp.MustCompile(`^custom:[a-z][a-z0-9_]*:[a-z][a-z0-9_]*$`)
var hgLikeLiteral = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// HGPermission 是目录业务模型。编码创建后不变，说明字段不参与 IAM 授权。
type HGPermission struct {
	ID          uint64 // 目录主键；不可使用输入编码代替更新目标。
	Version     uint64 // 目录编辑版本，从 1 开始。
	Code        string // 稳定的三段权限编码。
	Description string // 业务用途说明；旧数据可能为空。
	Example     string // 纯文本使用场景；空表示无示例。
	Custom      bool   // 后台创建且不占系统权限名的自定义项。
	InUse       bool   // 自定义项是否仍有角色或绑定子集引用，无论绑定是否有效。
}

// HGMutation 是已解析的目录写入命令；不携带授权身份、系统标志或角色关联。
type HGMutation struct {
	ID          uint64 // 更新或删除目标；创建时为 0。
	Version     uint64 // 更新或删除必填；创建时为 0。
	Code        string // 仅创建时可提交，须在 custom 命名空间。
	Description string // 创建及更新必填，最多 255 个字符。
	Example     string // 创建及更新可选，最多 512 个字符；空表示清除。
}

func hgAllowsCustomCode(hgCode string) bool {
	return len(hgCode) <= hgCodeLimit && hgCustomCode.MatchString(hgCode) && !HGPermissionPackage.HGPermission(hgCode).HGKnown()
}

func (hgCommand *HGMutation) hgNormalizeText() bool {
	hgCommand.Description = strings.TrimSpace(hgCommand.Description)
	hgCommand.Example = strings.TrimSpace(hgCommand.Example)
	return hgCommand.Description != "" && hgValidLength(hgCommand.Description, hgDescriptionLimit) && hgValidLength(hgCommand.Example, hgExampleLimit)
}

func hgValidLength(hgValue string, hgMax int) bool {
	return utf8.ValidString(hgValue) && utf8.RuneCountInString(hgValue) <= hgMax
}
