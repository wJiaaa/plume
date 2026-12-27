// release_test.go 验证 foxintro 按需懒编译、失败安全降级以及播完后着色器/画布/噪声图完整释放。
package foxintro

import (
	"errors"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func TestLazyInitAndReleaseCachedResources(t *testing.T) {
	ReleaseCachedResources()
	if HasCachedResources() {
		t.Fatal("释放后 HasCachedResources 应为 false")
	}

	// 仅初始化纯数据 Scene 时，不得触发任何着色器编译或噪声图集分配。
	sc := NewScene(SceneConfig{CanvasW: 640, CanvasH: 480, Scale: 1})
	sc.Step(1.0 / 60.0)
	if HasCachedResources() {
		t.Fatal("不播画面仅运行纯数据 Scene 时不应分配着色器或噪声图集")
	}

	if err := CompileShaders(); err != nil {
		t.Fatalf("CompileShaders 失败: %v", err)
	}
	if !HasCachedResources() {
		t.Fatal("CompileShaders 成功后 HasCachedResources 应为 true")
	}
	if NoiseBitmap() == nil {
		t.Fatal("NoiseBitmap 不应为 nil")
	}

	pl := NewPlayer(PlayerConfig{
		LogicalW: 800,
		LogicalH: 600,
	})
	if w, h := pl.CanvasSize(); w <= 0 || h <= 0 {
		t.Fatalf("新建 Player 应分配有效画布尺寸，实际=%dx%d", w, h)
	}

	// 重复 Close 幂等，且关闭后画布尺寸归零、调用 RenderFrame 不 panic。
	pl.Close()
	pl.Close()
	if w, h := pl.CanvasSize(); w != 0 || h != 0 {
		t.Fatalf("Player.Close 后画布应已清空，实际=%dx%d", w, h)
	}
	if w, h := pl.FoxCanvasSize(); w != 0 || h != 0 {
		t.Fatalf("Player.Close 后狐狸画布应已清空，实际=%dx%d", w, h)
	}
	pl.Render(nil, ui.Rect{W: 800, H: 600}, nil)

	// 释放全局着色器与噪声图缓存，并确认幂等与可二次重建。
	ReleaseCachedResources()
	ReleaseCachedResources()
	if HasCachedResources() {
		t.Fatal("ReleaseCachedResources 后不应残留任何已编译着色器或噪声图")
	}

	rebuilt, err := TryNewPlayer(PlayerConfig{LogicalW: 800, LogicalH: 600})
	if err != nil {
		t.Fatalf("释放后重新创建 Player 失败: %v", err)
	}
	defer func() {
		rebuilt.Close()
		ReleaseCachedResources()
	}()
	if !HasCachedResources() {
		t.Fatal("重建 Player 后应重新懒编译着色器")
	}
}

func TestTryNewPlayerHandlesShaderCompileFailureAndRetry(t *testing.T) {
	ReleaseCachedResources()
	orig := compileShaderFn
	t.Cleanup(func() {
		compileShaderFn = orig
		ReleaseCachedResources()
	})

	sentinel := errors.New("injected shader compile failure")
	compileShaderFn = func(string) (*shader.Shader, error) {
		return nil, sentinel
	}
	if _, err := TryNewPlayer(PlayerConfig{LogicalW: 800, LogicalH: 600}); !errors.Is(err, sentinel) {
		t.Fatalf("着色器编译失败时 TryNewPlayer 应返回错误而非 panic，实际=%v", err)
	}
	if HasCachedResources() {
		t.Fatal("编译失败后不应残留半初始化缓存")
	}

	// 失败后重试：恢复正常编译器后应能正常编译成功。
	compileShaderFn = orig
	pl, err := TryNewPlayer(PlayerConfig{LogicalW: 800, LogicalH: 600})
	if err != nil {
		t.Fatalf("失败后重试 TryNewPlayer 失败: %v", err)
	}
	pl.Close()
	ReleaseCachedResources()
}

func TestReleaseCachedResourcesReclaimsHeap(t *testing.T) {
	ReleaseCachedResources()
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	// 分配完整噪声图集（2048x768x4 ≈ 6.29MB）+ 7 个着色器 + 全套离屏画布。
	pl, err := TryNewPlayer(PlayerConfig{LogicalW: 1470, LogicalH: 923})
	if err != nil {
		t.Fatalf("TryNewPlayer 失败: %v", err)
	}
	_ = NoiseBitmap()
	runtime.GC()
	var during runtime.MemStats
	runtime.ReadMemStats(&during)

	pl.Close()
	pl = nil
	ReleaseCachedResources()
	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	t.Logf("HeapAlloc: before=%.2fMB during=%.2fMB after=%.2fMB",
		float64(before.HeapAlloc)/(1024*1024),
		float64(during.HeapAlloc)/(1024*1024),
		float64(after.HeapAlloc)/(1024*1024))
	if HasCachedResources() {
		t.Fatal("释放后 HasCachedResources 仍为 true")
	}
	reclaimed := int64(during.HeapAlloc) - int64(after.HeapAlloc)
	if reclaimed < 4*1024*1024 {
		t.Fatalf("释放着色器与 6MB 噪声图后回收堆内存不足，reclaimed=%d bytes (during=%d after=%d)",
			reclaimed, during.HeapAlloc, after.HeapAlloc)
	}
}
