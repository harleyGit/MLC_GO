package ConfigPackage

import (
	"os"
	"time"
	_ "time/tzdata" // 镜像未安装系统时区库时仍按配置计算业务日。

	"github.com/spf13/viper"
)

// HGMembershipEnabled 在匹配的 debug 配置中显式启用平台会员。
func HGMembershipEnabled() bool {
	return os.Getenv("MLC_MEMBERSHIP_ENABLED") == "true" &&
		os.Getenv("SERVER_ENV") == string(EnvDebug) && viper.GetString(hgLoadedEnvKey) == string(EnvDebug)
}

// HGMembershipZone 加载会员业务日期配置。部署后变更时区会改变每日幂等边界。
func HGMembershipZone() (*time.Location, error) {
	zone := os.Getenv("MLC_MEMBERSHIP_TIME_ZONE")
	if zone == "" {
		zone = "Asia/Shanghai"
	}
	return time.LoadLocation(zone)
}
