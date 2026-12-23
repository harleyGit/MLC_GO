package ConfigPackage

import (
	"os"
	"path/filepath"
	"testing"
)

// TestHGDebugTradeEnv 确保同一工作区切换到 pre/prod 时不会加载本机模拟部署配置。
func TestHGDebugTradeEnv(t *testing.T) {
	hgRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(hgRoot, "debug"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hgRoot, "MLC.env"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hgRoot, "debug", "trade.local.env"), []byte("MLC_TRADE_SIMULATION_DEPLOYMENT=isolated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MLC_CONFIG_DIR", hgRoot)
	for _, hgStage := range []string{"debug", "pre", "prod", ""} {
		t.Run(hgStage, func(t *testing.T) {
			t.Setenv("SERVER_ENV", hgStage)
			t.Setenv("MLC_TRADE_SIMULATION_DEPLOYMENT", "")
			if err := os.Unsetenv("MLC_TRADE_SIMULATION_DEPLOYMENT"); err != nil {
				t.Fatal(err)
			}
			if err := InitRuntimeEnv(); err != nil || os.Getenv("MLC_TRADE_SIMULATION_DEPLOYMENT") != "" {
				t.Fatal("普通工具不应读取主站模拟交易配置")
			}
			if err := HGInitBusinessRuntimeEnv(); err != nil {
				t.Fatal(err)
			}
			if (os.Getenv("MLC_TRADE_SIMULATION_DEPLOYMENT") == "isolated") != (hgStage == "debug") {
				t.Fatal("模拟部署配置越过阶段边界")
			}
		})
	}
}
