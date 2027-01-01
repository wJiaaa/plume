// release_test.go 验证 foxintro 按需懒编译、失败安全降级以及播完后着色器/画布/噪声图完整释放。
package foxintro

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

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

func TestPrecompileResourcesReadiesStartThenLateShaders(t *testing.T) {
	ReleaseCachedResources()
	t.Cleanup(ReleaseCachedResources)
	if err := PrecompileResources(context.Background()); err != nil {
		t.Fatalf("预编译失败: %v", err)
	}
	b := mustShaders()
	select {
	case <-b.late.done:
	case <-time.After(60 * time.Second):
		t.Fatal("后半段着色器迟迟没有就绪")
	}
	if b.fox.sh == nil || b.foxPix.sh == nil {
		t.Fatal("后半段的两个狐狸着色器都应编好")
	}
}

// 开场等不及放弃时会取消，后台那部分必须接着做完，下次启动才能马上开演。
func TestLatePreparationSurvivesGivingUp(t *testing.T) {
	ReleaseCachedResources()
	t.Cleanup(ReleaseCachedResources)
	givenUp, cancel := context.WithCancel(context.Background())
	cancel()
	if err := PrecompileResources(givenUp); !errors.Is(err, context.Canceled) {
		t.Fatalf("放弃后应立即返回取消，实际=%v", err)
	}
	b := mustShaders()
	select {
	case <-b.late.done:
	case <-time.After(60 * time.Second):
		t.Fatal("后台准备迟迟没有做完")
	}
	if b.late.err != nil {
		t.Fatalf("后台准备被一起取消了: %v", b.late.err)
	}
}

// 后半段着色器没编好时必须停在用到它们之前，否则主线程会干等着编译。
func TestPlayerHoldsBeforeLateShadersAreReady(t *testing.T) {
	ReleaseCachedResources()
	t.Cleanup(ReleaseCachedResources)
	pl := NewPlayer(PlayerConfig{
		LogicalW: 1470, LogicalH: 923,
		TargetWindowPt: [4]float64{115, 74, 1240, 760},
		LandingCellPt:  2,
		WindowVisual:   DefaultWindowVisualConfig(true, 1240, 760),
	})
	defer pl.Close()
	needsLate := func() bool {
		f := pl.Scene().Frame()
		return f.HasPx && (f.Px.Pix > 0.5 || f.Px.Body > 0.5) || f.HasFox && (f.Fox.Pix > 0.5 || f.Fox.Body > 0.5)
	}
	for pl.CanAdvance() {
		if needsLate() {
			t.Fatalf("%.3f 秒已用到后半段着色器，却还没有停住等待", pl.Scene().Time())
		}
		if pl.Scene().Time() > lateShadersFromSec+0.5 {
			t.Fatal("后半段着色器没编好时应停住")
		}
		pl.Tick(1000.0 / 30)
	}
	if needsLate() {
		t.Fatal("停住的那一帧自己也不能用到后半段着色器")
	}
	close(mustShaders().late.done)
	if !pl.CanAdvance() {
		t.Fatal("编好之后应接着演")
	}
}

// 后台还在用缓存时要求释放，应等用完再放，否则正在画的那条线程会读到已释放的噪声图。
func TestReleaseWaitsForBackgroundUse(t *testing.T) {
	ReleaseCachedResources()
	t.Cleanup(ReleaseCachedResources)
	keepResources(mustShaders())
	ReleaseCachedResources()
	if !HasCachedResources() {
		t.Fatal("后台还在用时不应释放")
	}
	dropResources()
	if HasCachedResources() {
		t.Fatal("后台用完后应补上之前要求的释放")
	}

	// 释放在前、后台使用在后：直接使用已持有的 b，不得经 ensureShaders 重建 cachedShaders，用完后同样清干净。
	b := mustShaders()
	if err := b.compileLate(); err != nil {
		t.Fatalf("compileLate 失败: %v", err)
	}
	ReleaseCachedResources()
	keepResources(b)
	pl := newPipelineWithBundle(b, 4, 4, 1)
	_ = append(pl.startWarmupsWithBundle(b), lateWarmupsWithBundle(b)...)
	pl.Close()
	resourceMu.Lock()
	recompiled := cachedShaders != nil
	resourceMu.Unlock()
	if recompiled {
		t.Fatal("释放后后台准备应直接复用传入 bundle，不得重新写入 cachedShaders")
	}
	_ = NoiseBitmap()
	dropResources()
	if HasCachedResources() {
		t.Fatal("开场已放弃后，后台用完应清掉重新建出的缓存")
	}
}
