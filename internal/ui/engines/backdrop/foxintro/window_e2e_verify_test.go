//go:build e2e

// window_e2e_verify_test.go 通过启动隔离的真窗口子进程验证透明系统窗口完整播放、
// 三段帧率统计、真窗口自动降档、两种 Dock 地面高度贴底、半途关闭无泄漏，以及
// 真实桌面 0.5s 浅/深总览图与不同鼠标位置跟随验收。
package foxintro

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func requireWindowE2E(t *testing.T) {
	t.Helper()
	if strings.TrimSpace(os.Getenv(envWindowE2E)) == "" {
		t.Skip("未设置 PLUME_FOX_WINDOW_E2E=1，跳过真实桌面透明系统窗口验收测试")
	}
}

func runWindowChild(t *testing.T, extraEnv map[string]string, timeout time.Duration) (windowRunReport, int) {
	t.Helper()
	reportPath := filepath.Join(t.TempDir(), "window-report.json")
	cmd := exec.Command(os.Args[0])
	env := append([]string(nil), os.Environ()...)
	env = append(env,
		envWindowMode+"=1",
		envReportPath+"="+reportPath,
	)
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	if err := cmd.Start(); err != nil {
		t.Fatalf("启动透明窗口子进程失败：%v", err)
	}
	pid := cmd.Process.Pid

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var runErr error
	select {
	case runErr = <-waitCh:
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-waitCh
		t.Fatalf("透明窗口子进程超时（%v），输出：\n%s", timeout, outBuf.String())
	}

	if strings.Contains(outBuf.String(), "panic:") {
		t.Fatalf("透明窗口子进程发生 panic：\n%s", outBuf.String())
	}
	if runErr != nil {
		t.Fatalf("透明窗口子进程退出失败（%v），输出：\n%s", runErr, outBuf.String())
	}

	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("读取透明窗口运行报告失败：%v\n输出：\n%s", err, outBuf.String())
	}
	var rep windowRunReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("解析透明窗口运行报告失败：%v\n原始内容：\n%s", err, string(raw))
	}
	if rep.Error != "" {
		t.Fatalf("透明窗口运行报告报错：%s", rep.Error)
	}

	// 核验进程彻底退出无残留。
	time.Sleep(100 * time.Millisecond)
	if err := exec.Command("ps", "-p", strconv.Itoa(pid)).Run(); err == nil {
		t.Fatalf("透明窗口关闭后检测到残留进程 pid=%d", pid)
	}
	return rep, pid
}

func assertTransparentOverlayInvariants(t *testing.T, rep windowRunReport) {
	t.Helper()
	if !rep.Accelerated {
		t.Errorf("原生透明窗口未启用 GPU 硬件加速（Accelerated=false）")
	}
	if rep.InspectSamples == 0 {
		t.Errorf("未采集到原生窗口属性巡检样本")
	}
	if rep.EverOpaque {
		t.Errorf("播放期间窗口出现不透明状态（EverOpaque=true）")
	}
	if rep.EverFocused {
		t.Errorf("播放期间透明窗口抢占了焦点（EverFocused=true）")
	}
	if rep.EverMouseBlocking {
		t.Errorf("播放期间透明窗口阻挡了鼠标穿透（EverMouseBlocking=true）")
	}
	if rep.MinLevel <= 0 {
		t.Errorf("透明窗口未保持置顶层（MinLevel=%d）", rep.MinLevel)
	}
	if rep.RemainingWindows != 0 {
		t.Errorf("退出后仍有残留窗口数=%d", rep.RemainingWindows)
	}
	t.Logf("[BOUNDS] actualBounds=%v layerRect=%v nativeFrame=%v targetWinPt=%v",
		rep.ActualBounds, rep.LayerRect, rep.NativeFrame, rep.TargetWinPt)
	if rep.ActualBounds != rep.LayerRect {
		t.Errorf("真窗口实际 Bounds 未铺满目标区域：actualBounds=%v layerRect=%v nativeFrame=%v",
			rep.ActualBounds, rep.LayerRect, rep.NativeFrame)
	}
}

// TestNativeTransparentWindowFullPlaybackAndFPS 验证用例 2.1 与 3.5：
// 在同一台本机上先后运行「基线（默认关 WindowVisual）」与「正式配置（打开 WindowVisual、BlankColor、
// LandingCellPt=1.5、Radius=10 并传入首页截图）」两次真实桌面透明原生窗口完整播放，
// 分别核验每段 ≥ 55fps、p95 ≤ 25ms，并对比两次三段帧率确保正式配置不低于基线（误差在测量波动内）。
func TestNativeTransparentWindowFullPlaybackAndFPS(t *testing.T) {
	requireWindowE2E(t)

	homeShotPath, _ := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "notes", "agy", "shots", "px-5-cut9", "home-1240x760-light.png"))
	if _, err := os.Stat(homeShotPath); err != nil {
		homeShotPath = ""
	}

	runOne := func(t *testing.T, label string, formal bool) windowRunReport {
		t.Helper()
		extra := map[string]string{
			envDurationSec: "13.4",
		}
		if formal {
			extra[envFormalVisual] = "1"
			if homeShotPath != "" {
				extra[envHomeUIImage] = homeShotPath
			}
		} else {
			extra[envFormalVisual] = "0"
		}
		rep, pid := runWindowChild(t, extra, 60*time.Second)
		assertTransparentOverlayInvariants(t, rep)

		if formal && (!rep.FormalVisual || !rep.HomeUILoaded || rep.HomeUIWidth <= 0 || rep.HomeUIHeight <= 0) {
			t.Fatalf("[%s] 正式视觉配置未生效：formal=%v homeLoaded=%v homeSize=%dx%d",
				label, rep.FormalVisual, rep.HomeUILoaded, rep.HomeUIWidth, rep.HomeUIHeight)
		}

		t.Logf("[%s] 真窗口完整播放完成：pid=%d formal=%v homeUI=%v(%dx%d) display=%v workArea=%v scale=%.1f layer=%v actualBounds=%v nativeFrame=%v ground=%.0fpt totalFrames=%d wall=%.0fms finalT=%.2fs droppedLong=%d(max=%.1fms)",
			label, pid, rep.FormalVisual, rep.HomeUILoaded, rep.HomeUIWidth, rep.HomeUIHeight,
			rep.DisplayBounds, rep.WorkArea, rep.ScaleFactor, rep.LayerRect, rep.ActualBounds, rep.NativeFrame, rep.GroundPt, rep.TotalFrames, rep.WallElapsedMS, rep.FinalTimeSec, rep.DroppedLongFrames, rep.MaxDroppedFrameMS)
		t.Logf("[%s] 开窗前基线（3次中位数）：GPU=%s (pct=%d%% samples=%v) CPUCores=%d Load1=%.2f (samples=%v raw=%s)",
			label, rep.Baseline.GPUUtilMedian, rep.Baseline.GPUMedianPct, rep.Baseline.GPUPctSamples,
			rep.Baseline.CPUCores, rep.Baseline.Load1Median, rep.Baseline.Load1Samples, rep.Baseline.LoadAvgRaw)
		for _, proc := range rep.Baseline.TopProcesses {
			t.Logf("  [TOP-PROC] %s", proc)
		}
		t.Logf("[%s] 播放结束参考占用（不参与忙碌判定）：GPU=[%s] LoadAvg=[%s] 最终画布 main=%dx%d fox=%dx%d 降档次数=%d",
			label, rep.GPUUtil, rep.LoadAvg, rep.FinalCanvasW, rep.FinalCanvasH, rep.FinalFoxW, rep.FinalFoxH, len(rep.Downgrades))
		for _, ev := range rep.Downgrades {
			t.Logf("  [DOWNGRADE frame=%d t=%.2fs] foxScale=%.3f scale=%.2f main=%dx%d fox=%dx%d",
				ev.Frame, ev.TimeSec, ev.FoxScale, ev.Scale, ev.MainW, ev.MainH, ev.FoxW, ev.FoxH)
		}
		t.Logf("[%s][FPS %s] frames=%d avgFPS=%.2f mean=%.2fms p50=%.2fms p95=%.2fms max=%.2fms",
			label, rep.PeekBeforeDowngrade.Name, rep.PeekBeforeDowngrade.Frames, rep.PeekBeforeDowngrade.AvgFPS,
			rep.PeekBeforeDowngrade.MeanMS, rep.PeekBeforeDowngrade.P50MS, rep.PeekBeforeDowngrade.P95MS, rep.PeekBeforeDowngrade.MaxMS)
		t.Logf("[%s][FPS %s] frames=%d avgFPS=%.2f mean=%.2fms p50=%.2fms p95=%.2fms max=%.2fms",
			label, rep.PeekAfterDowngrade.Name, rep.PeekAfterDowngrade.Frames, rep.PeekAfterDowngrade.AvgFPS,
			rep.PeekAfterDowngrade.MeanMS, rep.PeekAfterDowngrade.P50MS, rep.PeekAfterDowngrade.P95MS, rep.PeekAfterDowngrade.MaxMS)

		// 核验未传覆盖变量时，50ms 轮询只读系统光标传给 Scene 的坐标与窗口实际宽度比例一致（不调用 ScreenCursorToCanvas）。
		if !rep.CursorAt66.Recorded || !rep.CursorAt66.FromSystemCursor {
			t.Errorf("[%s] 6.6s 未走真实系统光标轮询读取路径：%+v", label, rep.CursorAt66)
		} else {
			cur := rep.CursorAt66
			if cur.WinBoundsW <= 0 || cur.WinBoundsH <= 0 || cur.CanvasW <= 0 || cur.CanvasH <= 0 || cur.Scale <= 0 {
				t.Errorf("[%s] 6.6s 窗口/画布尺寸或缩放无效：%+v", label, cur)
			} else {
				canvasLogicalW := float64(cur.CanvasW) / cur.Scale
				if math.Abs(canvasLogicalW-float64(cur.WinBoundsW)) > 1.0 {
					t.Errorf("[%s] 6.6s 画布逻辑宽与窗口实际宽偏差超过 1pt：canvasW/scale=%.2f winW=%d (canvasW=%d scale=%.2f)",
						label, canvasLogicalW, cur.WinBoundsW, cur.CanvasW, cur.Scale)
				}
				wantX := (float64(cur.ScreenX) - float64(cur.WinBoundsX)) / float64(cur.WinBoundsW) * float64(cur.CanvasW)
				wantY := (float64(cur.ScreenY) - float64(cur.WinBoundsY)) / float64(cur.WinBoundsH) * float64(cur.CanvasH)
				t.Logf("[%s][CURSOR @6.6s] CursorScreenPoint=(%d,%d) winBounds=(%d,%d,%d,%d) canvas=%dx%d scale=%.2f canvasW/scale=%.2f sceneMouse=(%.1f,%.1f) want=(%.1f,%.1f) gaze=(%.3f,%.3f)",
					label, cur.ScreenX, cur.ScreenY,
					cur.WinBoundsX, cur.WinBoundsY, cur.WinBoundsW, cur.WinBoundsH,
					cur.CanvasW, cur.CanvasH, cur.Scale, canvasLogicalW,
					cur.SceneMouseX, cur.SceneMouseY, wantX, wantY,
					rep.GazeAt66.GX, rep.GazeAt66.GY)
				if math.Abs(cur.SceneMouseX-wantX) > 0.5 || math.Abs(cur.SceneMouseY-wantY) > 0.5 {
					t.Errorf("[%s] 传给 Scene 的画布光标坐标与按实际窗口比例换算不一致：got=(%.1f,%.1f) want=(%.1f,%.1f)",
						label, cur.SceneMouseX, cur.SceneMouseY, wantX, wantY)
				}
				if cur.WinBoundsX != rep.ActualBounds[0] || cur.WinBoundsY != rep.ActualBounds[1] ||
					cur.WinBoundsW != rep.ActualBounds[2] || cur.WinBoundsH != rep.ActualBounds[3] {
					t.Errorf("[%s] 6.6s 窗口 Bounds 与首帧记录不一致：cursorWin=(%d,%d,%d,%d) actualBounds=%v",
						label, cur.WinBoundsX, cur.WinBoundsY, cur.WinBoundsW, cur.WinBoundsH, rep.ActualBounds)
				}
			}
		}

		baselineBusy, busyReason := isBaselineBusy(rep.Baseline)
		if baselineBusy {
			t.Logf("[%s][BASELINE BUSY] %s", label, busyReason)
		}
		for _, seg := range rep.Segments {
			t.Logf("[%s][FPS %s] frames=%d avgFPS=%.2f mean=%.2fms p50=%.2fms p95=%.2fms max=%.2fms",
				label, seg.Name, seg.Frames, seg.AvgFPS, seg.MeanMS, seg.P50MS, seg.P95MS, seg.MaxMS)
			if seg.Frames < 30 {
				t.Errorf("[%s] 分段 %s 帧数过少：%d", label, seg.Name, seg.Frames)
			}
			if seg.AvgFPS < 55.0 {
				if baselineBusy {
					t.Logf("[WARN 开窗前基线忙][%s] 分段 %s 平均帧率 %.2f < 55（%s）", label, seg.Name, seg.AvgFPS, busyReason)
				} else {
					t.Errorf("[%s] 分段 %s 平均帧率低于 55fps：%.2f（p95=%.2fms, 基线 GPU=%d%% Load1=%.2f/%d核）",
						label, seg.Name, seg.AvgFPS, seg.P95MS, rep.Baseline.GPUMedianPct, rep.Baseline.Load1Median, rep.Baseline.CPUCores)
				}
			}
			if seg.P95MS > 25.0 {
				if baselineBusy {
					t.Logf("[WARN 开窗前基线忙][%s] 分段 %s 95 分位帧间隔 %.2fms > 25ms（avgFPS=%.2f, %s）",
						label, seg.Name, seg.P95MS, seg.AvgFPS, busyReason)
				} else {
					t.Errorf("[%s] 分段 %s 95 分位帧间隔超过 25ms：%.2fms（avgFPS=%.2f, 基线 GPU=%d%% Load1=%.2f/%d核）",
						label, seg.Name, seg.P95MS, seg.AvgFPS, rep.Baseline.GPUMedianPct, rep.Baseline.Load1Median, rep.Baseline.CPUCores)
				}
			}
		}
		return rep
	}

	var baseRep, formalRep windowRunReport
	t.Run("baseline_off", func(t *testing.T) {
		baseRep = runOne(t, "baseline_off", false)
	})
	t.Run("formal_visual_on", func(t *testing.T) {
		formalRep = runOne(t, "formal_visual_on", true)
	})

	if len(baseRep.Segments) == len(formalRep.Segments) && len(baseRep.Segments) == 3 {
		baseBusy, _ := isBaselineBusy(baseRep.Baseline)
		formalBusy, _ := isBaselineBusy(formalRep.Baseline)
		for i := range baseRep.Segments {
			bSeg := baseRep.Segments[i]
			fSeg := formalRep.Segments[i]
			fpsDelta := fSeg.AvgFPS - bSeg.AvgFPS
			p95Delta := fSeg.P95MS - bSeg.P95MS
			t.Logf("[3.5 对比 %s] baseline=(%.2ffps, p95=%.2fms) vs formal=(%.2ffps, p95=%.2fms) delta=(%+.2ffps, %+.2fms)",
				bSeg.Name, bSeg.AvgFPS, bSeg.P95MS, fSeg.AvgFPS, fSeg.P95MS, fpsDelta, p95Delta)
			if !baseBusy && !formalBusy {
				if fpsDelta < -2.0 {
					t.Errorf("3.5 正式配置分段 %s 平均帧率低于基线超过波动阈值（2fps）：formal=%.2f baseline=%.2f",
						bSeg.Name, fSeg.AvgFPS, bSeg.AvgFPS)
				}
				if p95Delta > 3.0 {
					t.Errorf("3.5 正式配置分段 %s p95 高于基线超过波动阈值（3ms）：formal=%.2fms baseline=%.2fms",
						bSeg.Name, fSeg.P95MS, bSeg.P95MS)
				}
			}
		}
	}
}

// TestNativeTransparentWindowDowngrade 验证在真实透明窗口中由 foxintro.Player 驱动播放时，
// t > 0.95s 后人为注入 33.3ms 慢帧间隔能真实触发狐狸画布与整体缩放两级降档。
func TestNativeTransparentWindowDowngrade(t *testing.T) {
	requireWindowE2E(t)

	rep, _ := runWindowChild(t, map[string]string{
		envDurationSec:  "4.5",
		envInitFoxScale: "0.62",
		envSlowAfterSec: "0.95",
		envSlowMS:       "33.3",
	}, 40*time.Second)
	assertTransparentOverlayInvariants(t, rep)

	t.Logf("真窗口降档事件共 %d 次，终态画布 main=%dx%d fox=%dx%d",
		len(rep.Downgrades), rep.FinalCanvasW, rep.FinalCanvasH, rep.FinalFoxW, rep.FinalFoxH)
	for _, ev := range rep.Downgrades {
		t.Logf("  [DOWNGRADE frame=%d t=%.2fs] foxScale=%.3f scale=%.2f main=%dx%d fox=%dx%d",
			ev.Frame, ev.TimeSec, ev.FoxScale, ev.Scale, ev.MainW, ev.MainH, ev.FoxW, ev.FoxH)
	}

	var sawFoxDrop, sawScaleDrop bool
	initMainW := int(math.Round(float64(rep.LayerRect[2]) * rep.ScaleFactor))
	for _, ev := range rep.Downgrades {
		if ev.FoxScale <= 0.501 {
			sawFoxDrop = true
		}
		if ev.Scale < rep.ScaleFactor-0.1 && ev.MainW < initMainW {
			sawScaleDrop = true
		}
	}
	if !sawFoxDrop || !sawScaleDrop {
		t.Fatalf("真窗口未观测到完整两级降档：foxDrop=%v scaleDrop=%v events=%+v", sawFoxDrop, sawScaleDrop, rep.Downgrades)
	}
}

// TestNativeTransparentWindowGroundHeights 验证用例 2.2：
// 主屏有菜单栏下分别测试 Dock 自动隐藏（ground=0）和模拟常驻 Dock（ground=76pt），
// 截取真实窗口画面量测狐狸底边均紧贴各自地面线。
func TestNativeTransparentWindowGroundHeights(t *testing.T) {
	requireWindowE2E(t)

	const (
		autoHideGround = 0.0
		dockedGround   = 76.0
	)

	dir0 := t.TempDir()
	rep0, _ := runWindowChild(t, map[string]string{
		envDurationSec:    "5.1",
		envGroundOverride: "0",
		envCaptureTimes:   "5.0",
		envCaptureDir:     dir0,
	}, 40*time.Second)
	assertTransparentOverlayInvariants(t, rep0)

	dir76 := t.TempDir()
	rep76, _ := runWindowChild(t, map[string]string{
		envDurationSec:    "5.1",
		envGroundOverride: "76",
		envCaptureTimes:   "5.0",
		envCaptureDir:     dir76,
	}, 40*time.Second)
	assertTransparentOverlayInvariants(t, rep76)

	if len(rep0.Captures) != 1 || len(rep76.Captures) != 1 || rep0.Captures[0].Path == "" || rep76.Captures[0].Path == "" {
		t.Fatalf("地面高度验收抓帧失败：rep0=%+v rep76=%+v", rep0.Captures, rep76.Captures)
	}
	if rep0.Captures[0].Width != rep0.LayerRect[2] || rep0.Captures[0].Height != rep0.LayerRect[3] {
		t.Errorf("ground=0 原始抓帧尺寸与请求窗口不一致：raw=%dx%d layer=%dx%d",
			rep0.Captures[0].Width, rep0.Captures[0].Height, rep0.LayerRect[2], rep0.LayerRect[3])
	}
	if rep76.Captures[0].Width != rep76.LayerRect[2] || rep76.Captures[0].Height != rep76.LayerRect[3] {
		t.Errorf("ground=76 原始抓帧尺寸与请求窗口不一致：raw=%dx%d layer=%dx%d",
			rep76.Captures[0].Width, rep76.Captures[0].Height, rep76.LayerRect[2], rep76.LayerRect[3])
	}

	img0 := mustReadRGBA(t, rep0.Captures[0].Path)
	img76 := mustReadRGBA(t, rep76.Captures[0].Path)
	t.Logf("[GROUND RAW] autoHide=%dx%d docked=%dx%d", rep0.Captures[0].Width, rep0.Captures[0].Height, rep76.Captures[0].Width, rep76.Captures[0].Height)

	paw0, pawTop0, ear0, nose0 := measureWindowFoxGroundAnchors(img0, autoHideGround)
	paw76, pawTop76, ear76, nose76 := measureWindowFoxGroundAnchors(img76, dockedGround)
	layerH := float64(img0.Bounds().Dy())
	want0 := img0.Bounds().Dy() - 1 - int(math.Round(autoHideGround))
	want76 := img76.Bounds().Dy() - 1 - int(math.Round(dockedGround))
	s0 := (layerH - autoHideGround) * 0.248
	s76 := (layerH - dockedGround) * 0.248

	// 用 ground=0 实测锚点标定狐狸各部位相对世界地面线 O.y 的高度（单位：S），
	// 再预测 ground=76pt 时的理论像素位置并反推实测地面线，验证几何严丝合缝（≤ 3pt）。
	predNose76 := float64(want76) - (float64(want0-nose0)/s0)*s76
	predEar76 := float64(want76) - (float64(want0-ear0)/s0)*s76
	predPawTop76 := float64(want76) - (float64(want0-pawTop0)/s0)*s76
	estGroundY76 := float64(nose76) + (float64(want0-nose0)/s0)*s76

	t.Logf("[GROUND auto-hide=0pt] layerH=%d imgH=%d method=%s pawBottom=%d pawTop=%d earTop=%d noseY=%d groundY=%d",
		rep0.LayerRect[3], img0.Bounds().Dy(), rep0.Captures[0].Method, paw0, pawTop0, ear0, nose0, want0)
	t.Logf("[GROUND docked=76pt]   layerH=%d imgH=%d method=%s pawBottom=%d pawTop=%d(pred=%.1f) earTop=%d(pred=%.1f) noseY=%d(pred=%.1f) groundY=%d(est=%.1f)",
		rep76.LayerRect[3], img76.Bounds().Dy(), rep76.Captures[0].Method,
		paw76, pawTop76, predPawTop76, ear76, predEar76, nose76, predNose76, want76, estGroundY76)

	// 1) 自动隐藏时双爪底边直接贴合窗口最底边地面线；
	// 2) 常驻 Dock(76pt) 时双爪趴扣在地面线 y=846 上（爪顶在地面线上方，爪肉垫略扣过地面线约 0.08*S ≈ 18pt）；
	// 3) 爪顶、鼻头、耳尖在 76pt 下的真实画面位置与地面线抬升后的理论投影偏差均 ≤ 3 逻辑像素。
	if paw0 < 0 || absInt(paw0-want0) > 3 {
		t.Errorf("Dock 自动隐藏时狐狸爪底未贴地面线：pawBottom=%d groundY=%d", paw0, want0)
	}
	if pawTop0 < 0 || pawTop76 < 0 || paw76 < want76-4 || paw76 > want76+24 || pawTop76 >= want76 {
		t.Errorf("模拟常驻 Dock(76pt) 时狐狸前爪未搭在地面线上：pawTop=%d pawBottom=%d groundY=%d", pawTop76, paw76, want76)
	}
	if math.Abs(float64(pawTop76)-predPawTop76) > 3.0 {
		t.Errorf("76pt 爪顶实测偏离理论地面线投影：got=%d pred=%.1f", pawTop76, predPawTop76)
	}
	if math.Abs(float64(nose76)-predNose76) > 3.0 || math.Abs(estGroundY76-float64(want76)) > 3.0 {
		t.Errorf("76pt 鼻头实测/反推地面线偏离：nose=%d pred=%.1f estGround=%.1f want=%d", nose76, predNose76, estGroundY76, want76)
	}
	if math.Abs(float64(ear76)-predEar76) > 3.0 {
		t.Errorf("76pt 耳尖实测偏离理论地面线投影：got=%d pred=%.1f", ear76, predEar76)
	}

	if shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_FULL_SHOTS_DIR")); shotsDir != "" {
		// 叠中灰底并标出地面线保存双图对照，便于肉眼直观检查。
		left := compositePremulOnRGB(img0, color.RGBA{R: 120, G: 126, B: 138, A: 255})
		right := compositePremulOnRGB(img76, color.RGBA{R: 120, G: 126, B: 138, A: 255})
		drawHorizontalLine(left, want0, color.RGBA{R: 60, G: 230, B: 140, A: 255})
		drawHorizontalLine(right, want76, color.RGBA{R: 60, G: 230, B: 140, A: 255})
		lSmall := resizeBox(left, 640, 400)
		rSmall := resizeBox(right, 640, 400)
		strip := hstackImages(lSmall, rSmall)
		out := filepath.Join(shotsDir, "ground-compare.png")
		if err := savePNG(out, strip); err != nil {
			t.Fatalf("保存地面高度对照图失败：%v", err)
		}
		t.Logf("已保存地面高度对照图：%s", out)
	}
}

// TestNativeTransparentWindowMidAbort 验证用例 2.3：
// 播到一半主动关闭窗口，断言无 panic、无残留窗口、无残留进程。
func TestNativeTransparentWindowMidAbort(t *testing.T) {
	requireWindowE2E(t)

	rep, pid := runWindowChild(t, map[string]string{
		envDurationSec: "13.4",
		envAbortAtSec:  "4.5",
	}, 30*time.Second)
	assertTransparentOverlayInvariants(t, rep)

	t.Logf("[MID-ABORT] pid=%d aborted=%v finalT=%.2fs frames=%d remainingWin=%d",
		pid, rep.Aborted, rep.FinalTimeSec, rep.TotalFrames, rep.RemainingWindows)
	if !rep.Aborted {
		t.Errorf("预期半途关闭标记 aborted=true，实际为 false")
	}
	if rep.FinalTimeSec < 4.3 || rep.FinalTimeSec > 6.0 {
		t.Errorf("半途关闭时刻异常：finalT=%.2fs（期望约 4.5s）", rep.FinalTimeSec)
	}
}

// TestNativeTransparentWindowRealDesktopAcceptance 执行真实桌面验收：
// 1) 从头播到尾每 0.5 秒截取自己窗口的透明画面，校验无黑底与原始抓帧尺寸并拼成浅色/深色两张整段总览图；
// 2) 使用模拟坐标分别置于右上角与左下角各播一次，校验真窗口里眼睛与头转向一致并保存对照图。
func TestNativeTransparentWindowRealDesktopAcceptance(t *testing.T) {
	requireWindowE2E(t)

	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_FULL_SHOTS_DIR"))
	if shotsDir == "" {
		shotsDir = filepath.Join(t.TempDir(), "shots")
	}
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败：%v", err)
	}

	// 1) 从 0.1s 起，每 0.5s 采样直到 13.0s（共 27 帧，完整覆盖冒头、伸爪、穿玻璃、跃入、落地）。
	var times []string
	times = append(times, "0.1")
	for step := 1; step <= 26; step++ {
		times = append(times, fmt.Sprintf("%.1f", float64(step)*0.5))
	}

	capDir := t.TempDir()
	rep, _ := runWindowChild(t, map[string]string{
		envDurationSec:  "13.2",
		envCaptureTimes: strings.Join(times, ","),
		envCaptureDir:   capDir,
	}, 90*time.Second)
	assertTransparentOverlayInvariants(t, rep)

	if len(rep.Captures) != len(times) {
		t.Fatalf("总览抓帧数量不符：实际 %d，期望 %d", len(rep.Captures), len(times))
	}

	var tiles []*image.RGBA
	var labels []string
	var maxCapMS float64
	for i, c := range rep.Captures {
		if c.Path == "" || c.Method == "failed" {
			t.Fatalf("第 %d 帧（t=%.1fs）抓帧失败：%+v", i, c.TargetT, c)
		}
		if c.Width != rep.LayerRect[2] || c.Height != rep.LayerRect[3] {
			t.Errorf("第 %d 帧（t=%.1fs）原始抓帧尺寸与请求窗口不一致：raw=%dx%d window=%dx%d layer=%dx%d",
				i, c.TargetT, c.Width, c.Height, c.WindowW, c.WindowH, rep.LayerRect[2], rep.LayerRect[3])
		}
		if c.CaptureMS > maxCapMS {
			maxCapMS = c.CaptureMS
		}
		img := mustReadRGBA(t, c.Path)
		// 0.1s 窗外全透明，无黑底。
		if c.TargetT <= 0.15 && c.CornerAlpha > 4 {
			t.Errorf("0.1s 窗口外边角非透明：cornerAlpha=%d（疑出现黑底）", c.CornerAlpha)
		}
		// 5.0s 窗外顶角位于菜单栏柔和渐隐带，左侧暗幕区约 0.34（~87/255），绝非不透明黑底。
		if math.Abs(c.TargetT-5.0) < 0.05 {
			if c.CornerAlpha > 120 {
				t.Errorf("5.0s 窗口顶角不透明度过高：cornerAlpha=%d", c.CornerAlpha)
			}
			midAlpha := img.Pix[img.PixOffset(min(24, img.Bounds().Dx()-1), min(180, img.Bounds().Dy()-1))+3]
			t.Logf("[TRANSPARENCY 5.0s] topCornerAlpha=%d sideBackdropAlpha=%d (%.3f)", c.CornerAlpha, midAlpha, float64(midAlpha)/255.0)
			if midAlpha < 50 || midAlpha > 125 {
				t.Errorf("5.0s 窗外背景暗幕透明度偏离样片约 0.34：alpha=%d (%.3f)", midAlpha, float64(midAlpha)/255.0)
			}
		}
		if c.TargetT >= 1.0 && countNonTransparent(img) < 5000 {
			t.Errorf("t=%.1fs 画面疑似空白：非透明像素不足", c.TargetT)
		}
		tiles = append(tiles, img)
		labels = append(labels, fmt.Sprintf("%04.1fs", c.TargetT))
	}
	t.Logf("[OVERVIEW] 共截取 %d 帧真窗口透明画面，方式=%s 原始尺寸=%dx%d 单帧最大抓帧耗时=%.1fms 0.1s角alpha=%d 5.0s角alpha=%d",
		len(tiles), rep.Captures[0].Method, rep.Captures[0].Width, rep.Captures[0].Height, maxCapMS, rep.Captures[0].CornerAlpha, rep.Captures[10].CornerAlpha)

	lightPath := filepath.Join(shotsDir, "overview-light.png")
	darkPath := filepath.Join(shotsDir, "overview-dark.png")
	lightSheet := buildOverviewSheet(tiles, labels, color.RGBA{R: 232, G: 237, B: 245, A: 255}, color.RGBA{R: 210, G: 218, B: 230, A: 255})
	darkSheet := buildOverviewSheet(tiles, labels, color.RGBA{R: 24, G: 28, B: 40, A: 255}, color.RGBA{R: 46, G: 52, B: 70, A: 255})
	if err := savePNG(lightPath, lightSheet); err != nil {
		t.Fatalf("保存浅色总览图失败：%v", err)
	}
	if err := savePNG(darkPath, darkSheet); err != nil {
		t.Fatalf("保存深色总览图失败：%v", err)
	}
	t.Logf("已生成浅色总览：%s；深色总览：%s", lightPath, darkPath)

	// 2) 不同鼠标位置各播一次（右上角 vs 左下角），在 6.6s 验证眼神与头部朝向变化。
	dirTR := t.TempDir()
	repTR, _ := runWindowChild(t, map[string]string{
		envDurationSec:   "6.75",
		envMouseOverride: "0.90,0.12",
		envCaptureTimes:  "6.6",
		envCaptureDir:    dirTR,
	}, 40*time.Second)
	assertTransparentOverlayInvariants(t, repTR)

	dirBL := t.TempDir()
	repBL, _ := runWindowChild(t, map[string]string{
		envDurationSec:   "6.75",
		envMouseOverride: "0.10,0.99",
		envCaptureTimes:  "6.6",
		envCaptureDir:    dirBL,
	}, 40*time.Second)
	assertTransparentOverlayInvariants(t, repBL)

	t.Logf("[MOUSE 右上 0.90,0.12 @6.6s] GX=%.3f GY=%.3f Yaw=%.3f Pit=%.3f",
		repTR.GazeAt66.GX, repTR.GazeAt66.GY, repTR.GazeAt66.Yaw, repTR.GazeAt66.Pit)
	t.Logf("[MOUSE 左下 0.10,0.99 @6.6s] GX=%.3f GY=%.3f Yaw=%.3f Pit=%.3f",
		repBL.GazeAt66.GX, repBL.GazeAt66.GY, repBL.GazeAt66.Yaw, repBL.GazeAt66.Pit)

	if !repTR.GazeAt66.Recorded || !repBL.GazeAt66.Recorded {
		t.Fatalf("未记录到 6.6s 眼神注视样本：TR=%+v BL=%+v", repTR.GazeAt66, repBL.GazeAt66)
	}
	if repTR.GazeAt66.GX <= 0.25 || repTR.GazeAt66.GY <= 0.20 || repTR.GazeAt66.Yaw <= 0.08 || repTR.GazeAt66.Pit >= -0.04 {
		t.Errorf("鼠标在右上角时狐狸未转向右上：%+v", repTR.GazeAt66)
	}
	if repBL.GazeAt66.GX >= -0.25 || repBL.GazeAt66.GY >= -0.15 || repBL.GazeAt66.Yaw >= -0.08 || repBL.GazeAt66.Pit <= 0.02 {
		t.Errorf("鼠标在左下角时狐狸未转向左下：%+v", repBL.GazeAt66)
	}

	if len(repTR.Captures) == 1 && len(repBL.Captures) == 1 && repTR.Captures[0].Path != "" && repBL.Captures[0].Path != "" {
		if repTR.Captures[0].Width != repTR.LayerRect[2] || repTR.Captures[0].Height != repTR.LayerRect[3] {
			t.Errorf("右上角鼠标抓帧原始尺寸与请求窗口不一致：raw=%dx%d layer=%dx%d",
				repTR.Captures[0].Width, repTR.Captures[0].Height, repTR.LayerRect[2], repTR.LayerRect[3])
		}
		if repBL.Captures[0].Width != repBL.LayerRect[2] || repBL.Captures[0].Height != repBL.LayerRect[3] {
			t.Errorf("左下角鼠标抓帧原始尺寸与请求窗口不一致：raw=%dx%d layer=%dx%d",
				repBL.Captures[0].Width, repBL.Captures[0].Height, repBL.LayerRect[2], repBL.LayerRect[3])
		}
		imgTR := mustReadRGBA(t, repTR.Captures[0].Path)
		imgBL := mustReadRGBA(t, repBL.Captures[0].Path)
		headDiff := meanHeadPixelDiff(imgTR, imgBL)
		t.Logf("[MOUSE 头部画面差异] rawTR=%dx%d rawBL=%dx%d meanDiff=%.2f/255",
			repTR.Captures[0].Width, repTR.Captures[0].Height, repBL.Captures[0].Width, repBL.Captures[0].Height, headDiff)
		if headDiff < 3.0 {
			t.Errorf("不同鼠标位置下真窗口渲染出的狐狸头部几乎无差异：meanDiff=%.2f/255", headDiff)
		}
		compTR := resizeBox(compositePremulOnRGB(imgTR, color.RGBA{R: 232, G: 237, B: 245, A: 255}), 640, 400)
		compBL := resizeBox(compositePremulOnRGB(imgBL, color.RGBA{R: 232, G: 237, B: 245, A: 255}), 640, 400)
		mousePath := filepath.Join(shotsDir, "mouse-gaze.png")
		if err := savePNG(mousePath, hstackImages(compTR, compBL)); err != nil {
			t.Fatalf("保存鼠标跟随对照图失败：%v", err)
		}
		t.Logf("已生成鼠标跟随对照图：%s", mousePath)
	}
}

// measureWindowFoxGroundAnchors 在 5.0s 真窗口截图里量测四个零歧义几何锚点：
// 1) outerPawBottomY：左右前爪最外侧指头底边（外侧指头下方无手臂）；
// 2) outerPawTopY：左右前爪最外侧指头上沿（双爪顶边均不被窗口底边裁切）；
// 3) earTopY：狐狸双耳尖橙色实体最顶端；
// 4) noseCenterY：中轴线黑鼻头中心。
func measureWindowFoxGroundAnchors(img *image.RGBA, groundPt float64) (outerPawBottomY, outerPawTopY, earTopY, noseCenterY int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	s0 := (float64(h) - groundPt) * 0.248
	if s0 < 40 {
		s0 = 40
	}

	isOrangeFur := func(x, y int) bool {
		if x < 0 || x >= w || y < 0 || y >= h {
			return false
		}
		off := img.PixOffset(x, y)
		r := int(img.Pix[off])
		g := int(img.Pix[off+1])
		bl := int(img.Pix[off+2])
		a := int(img.Pix[off+3])
		return a >= 230 && r >= 130 && r-bl >= 50 && g <= 190
	}

	// 1) 外侧爪指水平带：5.0s 时爪心 world x=±1.10, z=0.86（透视投影后 |dx|≈1.24*s0），
	// 手臂向内下斜连到肩部 |x|=0.72；取最外侧爪指区间 |x - w/2| ∈ [1.42*s0, 1.62*s0]，下方无手臂干扰。
	outerPawBottomY = -1
	outerPawTopY = -1
	dxMin := int(math.Round(1.42 * s0))
	dxMax := int(math.Round(1.62 * s0))
	for y := h - 1; y >= h/2; y-- {
		hits := 0
		for dx := dxMin; dx <= dxMax; dx++ {
			if isOrangeFur(w/2-dx, y) {
				hits++
			}
			if isOrangeFur(w/2+dx, y) {
				hits++
			}
		}
		if hits >= 6 {
			outerPawBottomY = y
			break
		}
	}
	for y := h / 2; y < h; y++ {
		hits := 0
		for dx := dxMin; dx <= dxMax; dx++ {
			if isOrangeFur(w/2-dx, y) {
				hits++
			}
			if isOrangeFur(w/2+dx, y) {
				hits++
			}
		}
		if hits >= 6 {
			outerPawTopY = y
			break
		}
	}

	// 2) 双耳尖顶端。
	earTopY = -1
	ex0, ex1 := max(0, w/2-int(s0)), min(w-1, w/2+int(s0))
	for y := h / 4; y < h; y++ {
		hits := 0
		for x := ex0; x <= ex1; x++ {
			if isOrangeFur(x, y) {
				hits++
			}
		}
		if hits >= 6 {
			earTopY = y
			break
		}
	}

	// 3) 中轴线黑鼻头中心。
	noseCenterY = -1
	if earTopY > 0 {
		var sumY, cnt int
		yStart := min(h-1, earTopY+int(math.Round(0.8*s0)))
		yEnd := min(h-1, earTopY+int(math.Round(1.55*s0)))
		for y := yStart; y <= yEnd; y++ {
			for x := w/2 - 18; x <= w/2+18; x++ {
				off := img.PixOffset(x, y)
				r, g, bl, a := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2]), int(img.Pix[off+3])
				if a >= 240 && r <= 65 && g <= 55 && bl <= 55 {
					sumY += y
					cnt++
				}
			}
		}
		if cnt >= 20 {
			noseCenterY = sumY / cnt
		}
	}
	return outerPawBottomY, outerPawTopY, earTopY, noseCenterY
}

// isBaselineBusy 仅根据开窗前 3 次采样中位数判断本机是否繁忙（不计入本动画自身渲染占用）：
// GPU 中位数 ≥ 50% 或 1 分钟负载 ≥ 逻辑 CPU 核数×1.25 时判为繁忙。
func isBaselineBusy(b systemBaseline) (bool, string) {
	if b.GPUMedianPct >= 50 {
		return true, fmt.Sprintf("基线 GPU 中位数=%d%% >= 50%% (%s)", b.GPUMedianPct, b.GPUUtilMedian)
	}
	cores := b.CPUCores
	if cores <= 0 {
		cores = 4
	}
	loadThresh := float64(cores) * 1.25
	if b.Load1Median >= loadThresh {
		return true, fmt.Sprintf("基线 Load1=%.2f >= %.2f (%d核×1.25)", b.Load1Median, loadThresh, cores)
	}
	return false, ""
}

func meanHeadPixelDiff(a, b *image.RGBA) float64 {
	w := min(a.Bounds().Dx(), b.Bounds().Dx())
	h := min(a.Bounds().Dy(), b.Bounds().Dy())
	x0, x1 := w*3/10, w*7/10
	y0, y1 := h*45/100, h*95/100
	var sum float64
	var cnt int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			oa := a.PixOffset(x, y)
			ob := b.PixOffset(x, y)
			for c := 0; c < 3; c++ {
				sum += math.Abs(float64(a.Pix[oa+c]) - float64(b.Pix[ob+c]))
			}
			cnt += 3
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

func buildOverviewSheet(tiles []*image.RGBA, labels []string, deskBG, border color.RGBA) *image.RGBA {
	const (
		cols  = 6
		tileW = 320
		tileH = 200
		pad   = 10
	)
	rows := (len(tiles) + cols - 1) / cols
	outW := cols*tileW + (cols+1)*pad
	outH := rows*tileH + (rows+1)*pad
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	fillRect(out, out.Rect, border)

	for i, src := range tiles {
		col := i % cols
		row := i / cols
		ox := pad + col*(tileW+pad)
		oy := pad + row*(tileH+pad)

		comp := compositePremulOnRGB(src, deskBG)
		thumb := resizeBox(comp, tileW, tileH)
		for y := 0; y < tileH; y++ {
			for x := 0; x < tileW; x++ {
				so := thumb.PixOffset(x, y)
				do := out.PixOffset(ox+x, oy+y)
				copy(out.Pix[do:do+4], thumb.Pix[so:so+4])
			}
		}
		if i < len(labels) {
			drawBadgeLabel(out, ox+6, oy+6, labels[i])
		}
	}
	return out
}

func compositePremulOnRGB(src *image.RGBA, bg color.RGBA) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	br, bgc, bb := float64(bg.R), float64(bg.G), float64(bg.B)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(x, y)
			sr := float64(src.Pix[so])
			sg := float64(src.Pix[so+1])
			sb := float64(src.Pix[so+2])
			sa := float64(src.Pix[so+3]) / 255.0
			inv := 1.0 - sa
			do := out.PixOffset(x, y)
			out.Pix[do] = clampByte(sr + br*inv)
			out.Pix[do+1] = clampByte(sg + bgc*inv)
			out.Pix[do+2] = clampByte(sb + bb*inv)
			out.Pix[do+3] = 255
		}
	}
	return out
}

func resizeBox(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for dy := 0; dy < dstH; dy++ {
		y0 := dy * sh / dstH
		y1 := max(y0+1, (dy+1)*sh/dstH)
		for dx := 0; dx < dstW; dx++ {
			x0 := dx * sw / dstW
			x1 := max(x0+1, (dx+1)*sw/dstW)
			var sr, sg, sb, cnt uint64
			for sy := y0; sy < y1 && sy < sh; sy++ {
				for sx := x0; sx < x1 && sx < sw; sx++ {
					so := src.PixOffset(sx, sy)
					sr += uint64(src.Pix[so])
					sg += uint64(src.Pix[so+1])
					sb += uint64(src.Pix[so+2])
					cnt++
				}
			}
			if cnt == 0 {
				cnt = 1
			}
			do := out.PixOffset(dx, dy)
			out.Pix[do] = uint8(sr / cnt)
			out.Pix[do+1] = uint8(sg / cnt)
			out.Pix[do+2] = uint8(sb / cnt)
			out.Pix[do+3] = 255
		}
	}
	return out
}

func hstackImages(a, b *image.RGBA) *image.RGBA {
	w := a.Bounds().Dx() + b.Bounds().Dx()
	h := max(a.Bounds().Dy(), b.Bounds().Dy())
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < a.Bounds().Dy(); y++ {
		copy(out.Pix[out.PixOffset(0, y):out.PixOffset(a.Bounds().Dx(), y)], a.Pix[a.PixOffset(0, y):a.PixOffset(a.Bounds().Dx(), y)])
	}
	xOff := a.Bounds().Dx()
	for y := 0; y < b.Bounds().Dy(); y++ {
		copy(out.Pix[out.PixOffset(xOff, y):out.PixOffset(xOff+b.Bounds().Dx(), y)], b.Pix[b.PixOffset(0, y):b.PixOffset(b.Bounds().Dx(), y)])
	}
	return out
}

func fillRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	r = r.Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			off := img.PixOffset(x, y)
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
	}
}

func drawHorizontalLine(img *image.RGBA, y int, c color.RGBA) {
	if y < 0 || y >= img.Bounds().Dy() {
		return
	}
	for dy := -1; dy <= 1; dy++ {
		yy := y + dy
		if yy < 0 || yy >= img.Bounds().Dy() {
			continue
		}
		for x := 0; x < img.Bounds().Dx(); x++ {
			off := img.PixOffset(x, yy)
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
	}
}

func drawBadgeLabel(img *image.RGBA, x, y int, text string) {
	const scale = 2
	charW := 4 * scale
	padX, padY := 4, 3
	bw := len(text)*charW + padX*2
	bh := 5*scale + padY*2
	fillRect(img, image.Rect(x, y, x+bw, y+bh), color.RGBA{R: 16, G: 19, B: 28, A: 255})
	fg := color.RGBA{R: 240, G: 244, B: 252, A: 255}
	cx := x + padX
	cy := y + padY
	for _, r := range text {
		rows := tinyFontGlyph(r)
		for ry, bits := range rows {
			for rx := 0; rx < 3; rx++ {
				if bits&(1<<(2-rx)) != 0 {
					fillRect(img, image.Rect(cx+rx*scale, cy+ry*scale, cx+(rx+1)*scale, cy+(ry+1)*scale), fg)
				}
			}
		}
		cx += charW
	}
}

func tinyFontGlyph(r rune) [5]uint8 {
	switch r {
	case '0':
		return [5]uint8{7, 5, 5, 5, 7}
	case '1':
		return [5]uint8{2, 6, 2, 2, 7}
	case '2':
		return [5]uint8{7, 1, 7, 4, 7}
	case '3':
		return [5]uint8{7, 1, 7, 1, 7}
	case '4':
		return [5]uint8{5, 5, 7, 1, 1}
	case '5':
		return [5]uint8{7, 4, 7, 1, 7}
	case '6':
		return [5]uint8{7, 4, 7, 5, 7}
	case '7':
		return [5]uint8{7, 1, 2, 2, 2}
	case '8':
		return [5]uint8{7, 5, 7, 5, 7}
	case '9':
		return [5]uint8{7, 5, 7, 1, 7}
	case '.':
		return [5]uint8{0, 0, 0, 0, 2}
	case 's':
		return [5]uint8{0, 3, 6, 3, 6}
	default:
		return [5]uint8{}
	}
}

func mustReadRGBA(t *testing.T, path string) *image.RGBA {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开图片 %s 失败：%v", path, err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		t.Fatalf("解码图片 %s 失败：%v", path, err)
	}
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func savePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
