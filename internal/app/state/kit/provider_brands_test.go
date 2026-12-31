// provider_brands_test.go 回归验证供应商官方品牌识别优先级（名称 → 域名 → 模型多数）与零字母矢量徽章渲染。
package kit

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestBrandOfProviderPriority(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		models  []string
		want    ModelBrand
	}{
		{name: "Codex", baseURL: "https://relay.example.com/v1", want: BrandOpenAI},
		{name: "Qwen4", baseURL: "https://relay.example.com/v1", want: BrandQwen},
		{name: "Custom", baseURL: "https://api.anthropic.com/v1", want: BrandClaude},
		{name: "Custom", baseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", want: BrandQwen},
		{name: "Relay", baseURL: "https://relay.example.com/v1", models: []string{"deepseek-chat", "deepseek-reasoner", "gpt-4o"}, want: BrandDeepSeek},
		{name: "TiedRelay", baseURL: "https://relay.example.com/v1", models: []string{"gpt-4o", "claude-3-7-sonnet"}, want: BrandOther},
		{name: "Unknown", baseURL: "https://relay.example.com/v1", want: BrandOther},
	}
	for _, tc := range cases {
		if got := BrandOfProvider(tc.name, tc.baseURL, tc.models); got != tc.want {
			t.Errorf("BrandOfProvider(%q, %q, %v) = %q, want %q", tc.name, tc.baseURL, tc.models, got, tc.want)
		}
	}
}

func TestBuildProviderBrandBadgeRendersNoInitialText(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Row().Style(s.Padding(12), s.Gap(8)).Children(func() {
				BuildProviderBrandBadge(BrandOpenAI, llm.APIOpenAIResponses, 24, false)
				BuildProviderBrandBadge(BrandQwen, llm.APIOpenAIChat, 34, true)
				BuildProviderBrandBadge(BrandOther, llm.APIOpenAIResponses, 24, false)
				BuildProviderBrandBadge(BrandOther, llm.APIAnthropicMessages, 24, false)
				BuildProviderBrandBadge(BrandOther, llm.APIOpenAIChat, 24, true)
			})
		}, 260, 80)
		tt.SetDark(dark)
		tt.Frame()
		if texts := tt.Texts(); len(texts) != 0 {
			t.Fatalf("dark=%v 供应商徽章严禁渲染任何单字母/字符文本，got=%v", dark, texts)
		}
	}
}

func TestBrandMarkNamedBoolAndNilReaders(t *testing.T) {
	type customBool bool

	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	renderOne := func(build func()) ([]byte, bool) {
		tt := ui.NewTester(func() {
			theme.Bind(palSig)
			c := ui.Current()
			c.Root().Style(s.Background(palSig.Peek().Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(build)
		}, 64, 64)
		defer tt.Close()
		tt.Frame()
		if got := tt.Untracked(); len(got) > 0 {
			t.Fatalf("Untracked: %v", got)
		}
		if got := tt.OwnedWrites(); len(got) > 0 {
			t.Fatalf("OwnedWrites: %v", got)
		}
		if got := tt.StaticEffects(); len(got) > 0 {
			t.Fatalf("StaticEffects: %v", got)
		}
		return bytes.Clone(tt.Image().Pix), tt.FrameRequested()
	}

	plainIdle, _ := renderOne(func() {
		DrawModelBrandMark("bm-plain-idle", "gpt-5", "GPT-5", 24, false, false, false)
	})
	plainHover, _ := renderOne(func() {
		DrawModelBrandMark("bm-plain-hover", "gpt-5", "GPT-5", 24, false, true, false)
	})
	namedIdle, _ := renderOne(func() {
		DrawModelBrandMark("bm-named-idle", "gpt-5", "GPT-5", 24, customBool(false), customBool(false), false)
	})
	namedHover, _ := renderOne(func() {
		DrawModelBrandMark("bm-named-hover", "gpt-5", "GPT-5", 24, customBool(false), customBool(true), false)
	})
	if bytes.Equal(namedIdle, namedHover) {
		t.Fatal("DrawModelBrandMark 传入具名 customBool(true) 悬停态不应退化为静息态")
	}
	if !bytes.Equal(namedHover, plainHover) || !bytes.Equal(namedIdle, plainIdle) {
		t.Fatal("DrawModelBrandMark 具名 customBool 渲染像素应与内置 bool 一致")
	}

	_, namedActiveAnimating := renderOne(func() {
		DrawPlumeBrandMark("pm-named-active", 24, customBool(true), customBool(false), false)
	})
	if !namedActiveAnimating {
		t.Fatal("DrawPlumeBrandMark 传入具名 customBool(true) 活跃态应启动动画循环")
	}

	// 空函数与空信号/Memo/Async 指针须安全退化为 false，不得触发空指针解引用 panic。
	var (
		nilFn    func() bool
		nilSig   *ui.Signal[bool]
		nilMemo  *ui.Memo[bool]
		nilAsync *ui.Async[bool]
	)
	if pix, animating := renderOne(func() {
		DrawModelBrandMark("bm-nil-sig", "gpt-5", "GPT-5", 24, nilSig, nilMemo, false)
	}); animating || !bytes.Equal(pix, plainIdle) {
		t.Fatalf("nil *ui.Signal/*ui.Memo 应安全退化为静息态: animating=%v", animating)
	}
	if pix, animating := renderOne(func() {
		DrawModelBrandMark("bm-nil-async", "gpt-5", "GPT-5", 24, nilAsync, nilFn, false)
	}); animating || !bytes.Equal(pix, plainIdle) {
		t.Fatalf("nil *ui.Async/func 应安全退化为静息态: animating=%v", animating)
	}
}

func TestBrandMarkStaticScopeZeroStaticEffects(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Padding(8), s.Gap(8)).Children(func() {
			DrawModelBrandMark("bm-static-active", "gpt-5", "GPT-5", 24, true, false, false)
			DrawPlumeBrandMark("pm-static-active", 24, true, false, false)
			theme.ThemedBox(theme.Compute(true, theme.AccentViolet, 0.5), func() {
				DrawModelBrandMark("bm-themedbox-active", "claude-sonnet-4", "Claude", 24, true, false, false)
			})
		})
	}, 160, 64)
	defer tt.Close()
	tt.Frame()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("StaticReader/ThemedBox 下品牌微动效存在 Untracked: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticReader/ThemedBox 下品牌微动效不应注册无依赖 Watch (StaticEffects): %v", got)
	}
	if !tt.FrameRequested() {
		t.Fatal("StaticReader/ThemedBox 下 active=true 且 reduced=false 仍应保持帧循环运行")
	}
}

func TestBrandMarkDynamicScopeRecoversWhenReduceMotionTurnsOff(t *testing.T) {
	reducedSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     false,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		// 即使挂载瞬间传入了 reduced=true 快照，动态作用域也应跟随实时 theme.Reduced() 热恢复动画。
		DrawModelBrandMark("bm-dyn-recover", "gpt-5", "GPT-5", 24, true, false, true)
	}, 80, 80)
	defer tt.Close()
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("初始 ReduceMotion=on 时品牌徽标不应持续请求帧")
	}

	reducedSig.Set(false)
	tt.Frame()
	if !tt.FrameRequested() {
		t.Fatal("动态作用域热关 ReduceMotion 后品牌徽标必须恢复动画循环")
	}

	reducedSig.Set(true)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("再次开启 ReduceMotion 后品牌徽标必须立即停帧 0fps")
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
