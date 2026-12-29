package foxintro

import (
	"image"
	"math"
	"testing"

	backdropfox "plume/internal/ui/engines/backdrop/foxintro"
)

func TestDecideFoxIntroLaunchMatrix(t *testing.T) {
	cases := []struct {
		name              string
		in                FoxIntroLaunchInput
		wantPlay          bool
		wantMarkCompleted bool
		wantReason        string
	}{
		{
			name: "1.1_fresh_install_plays_and_marks_completed_immediately",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted:   false,
				OnboardingCompleted: false,
				GPUAccelerated:      true,
			},
			wantPlay:          true,
			wantMarkCompleted: true,
			wantReason:        "first_launch",
		},
		{
			name: "1.1_second_launch_skips_after_completed",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted:   true,
				OnboardingCompleted: true,
				GPUAccelerated:      true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "already_completed",
		},
		{
			name: "1.2_legacy_user_upgrade_plays_once",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted:   false,
				OnboardingCompleted: true,
				GPUAccelerated:      true,
			},
			wantPlay:          true,
			wantMarkCompleted: true,
			wantReason:        "upgrade_first_launch",
		},
		{
			name: "1.4_skip_env_blocks_without_mutating_prefs",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				SkipEnv:           true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "skip_env",
		},
		{
			name: "1.4_e2e_hidden_blocks_by_default",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				E2EHiddenEnv:      true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "e2e_hidden",
		},
		{
			name: "1.4_force_show_overrides_completed_and_e2e_hidden",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: true,
				E2EHiddenEnv:      true,
				ForceShowEnv:      true,
				GPUAccelerated:    true,
			},
			wantPlay:          true,
			wantMarkCompleted: false,
			wantReason:        "force_show_env",
		},
		{
			name: "3.1_reduce_motion_skips_and_marks_completed",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				ReduceMotion:      true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: true,
			wantReason:        "reduce_motion",
		},
		{
			name: "3.1_no_gpu_acceleration_skips_and_marks_completed",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				GPUAccelerated:    false,
			},
			wantPlay:          false,
			wantMarkCompleted: true,
			wantReason:        "no_gpu_acceleration",
		},
		{
			name: "3.5_deep_link_skips_and_preserves_unplayed_flag",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				HasDeepLink:       true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "deep_link",
		},
		{
			name: "3.5_ota_relaunch_skips_and_preserves_unplayed_flag",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				IsOTARelaunch:     true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "ota_relaunch",
		},
		{
			name: "3.5_opened_at_login_skips_and_preserves_unplayed_flag",
			in: FoxIntroLaunchInput{
				FoxIntroCompleted: false,
				OpenedAtLogin:     true,
				GPUAccelerated:    true,
			},
			wantPlay:          false,
			wantMarkCompleted: false,
			wantReason:        "opened_at_login",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideFoxIntroLaunch(tc.in)
			if got.ShouldPlay != tc.wantPlay || got.ShouldMarkCompleted != tc.wantMarkCompleted || got.Reason != tc.wantReason {
				t.Fatalf("DecideFoxIntroLaunch(%+v) = %+v, want play=%v mark=%v reason=%q",
					tc.in, got, tc.wantPlay, tc.wantMarkCompleted, tc.wantReason)
			}
		})
	}
}

func TestHasDeepLinkArg(t *testing.T) {
	if HasDeepLinkArg([]string{"plume"}) {
		t.Fatal("无深链参数时应返回 false")
	}
	if !HasDeepLinkArg([]string{"plume", "PLUME://open-session?id=abc"}) {
		t.Fatal("包含 plume:// 参数时应返回 true")
	}
	if HasDeepLinkArg([]string{"plume", "--flag=1"}) {
		t.Fatal("普通参数不应误判为深链")
	}
}

func TestResolveFoxIntroLayoutMultiMonitorAndExtremes(t *testing.T) {
	primary := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}
	secondary := DisplaySpec{
		Bounds:    image.Rect(1470, 0, 3390, 1080),
		WorkArea:  image.Rect(1470, 25, 3390, 1012),
		Scale:     1,
		IsPrimary: false,
	}
	screens := []DisplaySpec{primary, secondary}

	// 1. 多显示器：主窗口在副屏上，必须选副屏并正确计算 Dock 地面高度。
	secWin := image.Rect(1700, 140, 2940, 900)
	secLayout := ResolveFoxIntroLayout(secWin, screens)
	if !secLayout.Playable {
		t.Fatalf("副屏正常窗口应可播: %+v", secLayout)
	}
	if secLayout.LayerRect != image.Rect(1470, 25, 3390, 1080) {
		t.Fatalf("副屏透明层应铺满菜单栏下方区域，实际=%v", secLayout.LayerRect)
	}
	if secLayout.GroundPt != 68 {
		t.Fatalf("副屏 Dock 高度应为 1080-1012=68，实际=%v", secLayout.GroundPt)
	}
	wantLocal := image.Rect(230, 115, 1470, 875)
	if secLayout.TargetWindowLocal != wantLocal {
		t.Fatalf("副屏目标窗口局部坐标=%v, want=%v", secLayout.TargetWindowLocal, wantLocal)
	}

	// 2. 贴屏幕右下角的小窗口（最小尺寸 760x500）。
	cornerWin := image.Rect(1470-760, 956-500, 1470, 956)
	cornerLayout := ResolveFoxIntroLayout(cornerWin, screens)
	if !cornerLayout.Playable {
		t.Fatalf("贴右下角最小尺寸窗口应可播: %+v", cornerLayout)
	}
	if cornerLayout.TargetWindowLocal.Dx() != 760 || cornerLayout.TargetWindowLocal.Dy() != 500 {
		t.Fatalf("最小尺寸目标窗口宽高应保持 760x500，实际=%v", cornerLayout.TargetWindowLocal)
	}

	// 3. 最大化窗口（铺满主屏 WorkArea）。
	maxWin := primary.WorkArea
	maxLayout := ResolveFoxIntroLayout(maxWin, screens)
	if !maxLayout.Playable {
		t.Fatalf("最大化窗口应可播: %+v", maxLayout)
	}
	if maxLayout.TargetWindowLocal != image.Rect(0, 0, 1470, 923) {
		t.Fatalf("最大化窗口局部坐标应铺满透明层，实际=%v", maxLayout.TargetWindowLocal)
	}

	// 4. 3.8 实际透明层 Bounds 偏移且足够大 → 按实际大小重算；过小 → 不可播。
	shiftedActual := image.Rect(100, 33, 1470, 956)
	adapted := AdaptFoxIntroLayoutToActualBounds(maxLayout, shiftedActual, image.Rect(120, 100, 1360, 860))
	if !adapted.Playable {
		t.Fatalf("略微偏移但仍容纳主窗口的实际透明层应自适应可播: %+v", adapted)
	}
	if adapted.LayerRect != shiftedActual {
		t.Fatalf("自适应后 LayerRect 必须采用实际值=%v, got=%v", shiftedActual, adapted.LayerRect)
	}
	if adapted.TargetWindowLocal != image.Rect(20, 67, 1260, 827) {
		t.Fatalf("自适应后 TargetWindowLocal=%v", adapted.TargetWindowLocal)
	}

	tooSmall := AdaptFoxIntroLayoutToActualBounds(maxLayout, image.Rect(0, 33, 400, 333), cornerWin)
	if tooSmall.Playable || tooSmall.Reason != "overlay_too_small" {
		t.Fatalf("过小的实际透明层必须放弃播放，got=%+v", tooSmall)
	}

	// 4b. 3.8 透明层虽大于 640x420 下限（1000x700），但无法完整装下 1240x760 主窗口 → 不可播。
	smallerThanWin := AdaptFoxIntroLayoutToActualBounds(
		maxLayout,
		image.Rect(0, 33, 1000, 733),
		image.Rect(100, 100, 1340, 860),
	)
	if smallerThanWin.Playable || smallerThanWin.Reason != "window_exceeds_overlay" {
		t.Fatalf("1000x700 透明层无法完整装下 1240x760 主窗口，必须放弃播放，got=%+v", smallerThanWin)
	}

	// 4c. 3.8 透明层尺寸够大但主窗口有一边探出层外 → 不可播；四边恰好贴边（允许阴影出界）→ 可播。
	edgeExceed := AdaptFoxIntroLayoutToActualBounds(
		maxLayout,
		image.Rect(100, 33, 1470, 956),
		image.Rect(50, 100, 1290, 860),
	)
	if edgeExceed.Playable || edgeExceed.Reason != "window_exceeds_overlay" {
		t.Fatalf("主窗口左边探出透明层时必须放弃播放，got=%+v", edgeExceed)
	}
	exactEdge := AdaptFoxIntroLayoutToActualBounds(
		maxLayout,
		image.Rect(100, 33, 1340, 793),
		image.Rect(100, 33, 1340, 793),
	)
	if !exactEdge.Playable {
		t.Fatalf("主窗口四边恰好贴透明层边缘（允许阴影出界）应可播，got=%+v", exactEdge)
	}

	// 5. 空屏幕列表不 panic，优雅返回不可播。
	emptyLayout := ResolveFoxIntroLayout(cornerWin, nil)
	if emptyLayout.Playable || emptyLayout.Reason != "no_display" {
		t.Fatalf("空屏幕列表应返回不可播 no_display，got=%+v", emptyLayout)
	}
}

func TestFoxIntroLayoutDefaultCenteredWindow(t *testing.T) {
	mac14 := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}
	got := image.Rect(115, 114, 115+1240, 114+760)
	// 验证开场里的小窗口、狐狸、放大后主窗口三者中心在同一条竖线上，放大过程不横向漂移。
	introLayout := ResolveFoxIntroLayout(got, []DisplaySpec{mac14})
	if !introLayout.Playable {
		t.Fatalf("默认居中主窗口必须可播开场: %+v", introLayout)
	}
	sc := backdropfox.NewScene(backdropfox.SceneConfig{
		CanvasW: introLayout.LayerRect.Dx() * 2,
		CanvasH: introLayout.LayerRect.Dy() * 2,
		Scale:   2,
		Ground:  introLayout.GroundPt * 2,
		TargetWindow: [4]float64{
			float64(introLayout.TargetWindowLocal.Min.X * 2),
			float64(introLayout.TargetWindowLocal.Min.Y * 2),
			float64(introLayout.TargetWindowLocal.Dx() * 2),
			float64(introLayout.TargetWindowLocal.Dy() * 2),
		},
	})
	foxCenterPt := float64(introLayout.LayerRect.Dx()) * 0.5
	targetCenterPt := float64(introLayout.TargetWindowLocal.Min.X) + float64(introLayout.TargetWindowLocal.Dx())*0.5
	if math.Abs(foxCenterPt-targetCenterPt) > 1.0 {
		t.Fatalf("狐狸中心(%.2f)与主窗口中心(%.2f)未对齐", foxCenterPt, targetCenterPt)
	}
	for _, sampleT := range []float64{4.5, 6.0, 9.0, 11.5, 12.2, 12.6} {
		for sc.Time()+1e-6 < sampleT {
			sc.Step(1.0 / 60.0)
		}
		fp := sc.Frame()
		winCenterPt := float64(fp.CompSc.Win[0]+fp.CompSc.Win[2]*0.5) / 2.0
		if math.Abs(winCenterPt-foxCenterPt) > 1.0 {
			t.Fatalf("t=%.2fs 开场窗口中心(%.2fpt)偏离狐狸/主窗口轴线(%.2fpt)", sampleT, winCenterPt, foxCenterPt)
		}
	}
}
