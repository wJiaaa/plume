// runtime_memory_test.go 验证桌面端启动期 Go GC 默认参数应用及环境变量覆盖语义。
package shell

import (
	"runtime/debug"
	"testing"
)

func TestConfigureRuntimeMemoryDefaultsAndEnvOverride(t *testing.T) {
	origGC := debug.SetGCPercent(100)
	debug.SetGCPercent(origGC)
	origLimit := debug.SetMemoryLimit(-1)
	defer func() {
		debug.SetGCPercent(origGC)
		debug.SetMemoryLimit(origLimit)
	}()

	t.Run("applies_defaults_when_env_unset", func(t *testing.T) {
		t.Setenv("GOGC", "")
		t.Setenv("GOMEMLIMIT", "")
		debug.SetGCPercent(100)
		debug.SetMemoryLimit(2 << 30)

		configureRuntimeMemory()

		gotGC := debug.SetGCPercent(origGC)
		debug.SetGCPercent(gotGC)
		if gotGC != defaultDesktopGCPercent {
			t.Fatalf("默认 GOGC 应设为 %d，got=%d", defaultDesktopGCPercent, gotGC)
		}
		if gotLimit := debug.SetMemoryLimit(-1); gotLimit != defaultDesktopMemoryLimit {
			t.Fatalf("默认 GOMEMLIMIT 应设为 %d，got=%d", defaultDesktopMemoryLimit, gotLimit)
		}
	})

	t.Run("respects_explicit_env_override", func(t *testing.T) {
		t.Setenv("GOGC", "120")
		t.Setenv("GOMEMLIMIT", "1GiB")
		debug.SetGCPercent(120)
		debug.SetMemoryLimit(1 << 30)

		configureRuntimeMemory()

		gotGC := debug.SetGCPercent(origGC)
		debug.SetGCPercent(gotGC)
		if gotGC != 120 {
			t.Fatalf("显式配置 GOGC 时不得覆盖当前值：got=%d want=120", gotGC)
		}
		if gotLimit := debug.SetMemoryLimit(-1); gotLimit != 1<<30 {
			t.Fatalf("显式配置 GOMEMLIMIT 时不得覆盖当前值：got=%d want=%d", gotLimit, int64(1<<30))
		}
	})
}
