package display

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestParseAndFormatAvatar(t *testing.T) {
	validCases := []struct {
		raw  string
		want Avatar
		fmt  string
	}{
		{"cloud-violet", Avatar{Shape: "cloud", Color: "violet"}, "cloud-violet"},
		{"  Circle-Blue \n", Avatar{Shape: "circle", Color: "blue"}, "circle-blue"},
		{"BURST-PLUM", Avatar{Shape: "burst", Color: "plum"}, "burst-plum"},
	}
	for _, tc := range validCases {
		got, ok := ParseAvatar(tc.raw)
		if !ok || got != tc.want {
			t.Fatalf("ParseAvatar(%q) = (%+v, %v), want (%+v, true)", tc.raw, got, ok, tc.want)
		}
		if formatted := FormatAvatar(got); formatted != tc.fmt {
			t.Fatalf("FormatAvatar(%+v) = %q, want %q", got, formatted, tc.fmt)
		}
	}

	invalidCases := []string{
		"",
		"circle",
		"circle-blue-extra",
		"unknown-blue",
		"circle-unknown",
		"-blue",
		"circle-",
		"circle_blue",
	}
	for _, raw := range invalidCases {
		if got, ok := ParseAvatar(raw); ok {
			t.Fatalf("ParseAvatar(%q) = (%+v, true), want invalid", raw, got)
		}
	}
}

func TestHashedAvatarAndAssignAvatarsDeterminismAndNoCollision(t *testing.T) {
	builtinFallbacks := map[string]string{
		"general":     "circle-blue",
		"explore":     "drop-green",
		"review":      "squircle-pink",
		"verify":      "blob-teal",
		"plan":        "cloud-violet",
		"plan-review": "hexagon-indigo",
		"simple":      "pill-brown",
		"reason":      "triangle-orange",
	}
	fallback := func(name string) string { return builtinFallbacks[name] }

	orderA := []AvatarSeed{
		{Name: "general"},
		{Name: "explore"},
		{Name: "review"},
		{Name: "verify"},
		{Name: "plan"},
		{Name: "plan-review"},
		{Name: "simple"},
		{Name: "reason"},
		{Name: "boss"},
		{Name: "architect"},
		{Name: "qa-bot"},
		{Name: "docs-writer"},
		{Name: "explicit-custom", Avatar: "heart-rose"},
	}
	orderB := slices.Clone(orderA)
	slices.Reverse(orderB)

	assignedA := AssignAvatars(orderA, fallback)
	assignedB := AssignAvatars(orderB, fallback)
	if len(assignedA) != len(orderA) {
		t.Fatalf("AssignAvatars count = %d, want %d", len(assignedA), len(orderA))
	}

	seen := make(map[Avatar]string, len(assignedA))
	for _, seed := range orderA {
		faceA, okA := assignedA[seed.Name]
		faceB, okB := assignedB[seed.Name]
		if !okA || !okB {
			t.Fatalf("agent %q missing from assignment", seed.Name)
		}
		if faceA != faceB {
			t.Fatalf("order-dependent avatar for %q: A=%+v B=%+v", seed.Name, faceA, faceB)
		}
		if prev, dup := seen[faceA]; dup {
			t.Fatalf("avatar collision %+v between %q and %q", faceA, prev, seed.Name)
		}
		seen[faceA] = seed.Name
	}

	// 内置与自定义优先避免与已占用形状/颜色重叠。
	if got := assignedA["general"]; got != (Avatar{Shape: "circle", Color: "blue"}) {
		t.Fatalf("general fallback = %+v, want circle-blue", got)
	}
	if got := assignedA["explicit-custom"]; got != (Avatar{Shape: "heart", Color: "rose"}) {
		t.Fatalf("explicit-custom = %+v, want heart-rose", got)
	}

	// 校验无占用时 FNV-1a 哈希结果与 Electron 版 agent-avatar.ts 逐项一致（含非 ASCII 名称）。
	parityCases := []struct {
		name string
		want string
	}{
		{"boss", "arch-blue"},
		{"architect", "cloud-brown"},
		{"qa-bot", "burst-orange"},
		{"助手", "diamond-brown"},
	}
	for _, tc := range parityCases {
		if got := FormatAvatar(HashedAvatar(tc.name, nil)); got != tc.want {
			t.Fatalf("HashedAvatar(%q, nil) = %q, want %q (Electron parity)", tc.name, got, tc.want)
		}
	}

	// 单个 HashedAvatar 在传入 taken 后应避开已占用形状和颜色。
	taken := []Avatar{
		{Shape: "circle", Color: "blue"},
		{Shape: "drop", Color: "green"},
	}
	picked := HashedAvatar("boss", taken)
	if picked.Shape == "circle" || picked.Shape == "drop" || picked.Color == "blue" || picked.Color == "green" {
		t.Fatalf("HashedAvatar should avoid taken shapes & colors when unused exist, got %+v", picked)
	}
	if again := HashedAvatar("boss", taken); again != picked {
		t.Fatalf("HashedAvatar not deterministic: %+v vs %+v", picked, again)
	}
}

func TestFreshAvatarPrefersUnusedShapeAndColor(t *testing.T) {
	taken := []Avatar{
		{Shape: "circle", Color: "blue"},
		{Shape: "drop", Color: "green"},
		{Shape: "squircle", Color: "pink"},
	}
	got := FreshAvatarRand(taken, func(n int) int { return 0 })
	for _, used := range taken {
		if got.Shape == used.Shape {
			t.Fatalf("FreshAvatarRand reused shape %q from taken: %+v", used.Shape, got)
		}
		if got.Color == used.Color {
			t.Fatalf("FreshAvatarRand reused color %q from taken: %+v", used.Color, got)
		}
	}

	// 随机入口也应返回合法且未冲突的形象。
	randGot := FreshAvatar(taken)
	if _, ok := ParseAvatar(FormatAvatar(randGot)); !ok {
		t.Fatalf("FreshAvatar returned invalid avatar: %+v", randGot)
	}
	for _, used := range taken {
		if randGot.Shape == used.Shape || randGot.Color == used.Color {
			t.Fatalf("FreshAvatar reused shape or color when fresh ones exist: %+v", randGot)
		}
	}
}

func TestAgentAvatarSVGAllShapesColorsAndMoods(t *testing.T) {
	moods := []AvatarMood{
		AvatarMoodIdle,
		AvatarMoodWorking,
		AvatarMoodWaiting,
		AvatarMoodDone,
		AvatarMoodFailed,
		AvatarMoodStopped,
	}

	// 验证全部 16 形状 × 16 颜色 × 6 表情均可被 MyGo 解析且无不支持特性。
	for _, shape := range AvatarShapes {
		for _, color := range AvatarColors {
			if hex := AvatarColorHex(color); hex == "" || hex[0] != '#' {
				t.Fatalf("AvatarColorHex(%q) = %q, want hex color", color, hex)
			}
			_ = AvatarColorUI(color)
			for _, mood := range moods {
				raw := buildAgentAvatarSVGBytes(shape, color, mood, 1)
				parsed, err := ui.ParseSVG(raw)
				if err != nil {
					t.Fatalf("ParseSVG(%s-%s, %s) failed: %v", shape, color, mood, err)
				}
				if parsed == nil {
					t.Fatalf("ParseSVG(%s-%s, %s) returned nil", shape, color, mood)
				}
				if unsupported := parsed.Unsupported(); len(unsupported) > 0 {
					t.Fatalf("SVG(%s-%s, %s) has unsupported features: %v", shape, color, mood, unsupported)
				}
			}
		}
	}

	// 验证 AgentAvatarSVG 缓存命中与零值回退，并覆盖所有 16 形状 × 6 表情。
	for _, shape := range AvatarShapes {
		for _, mood := range moods {
			av := Avatar{Shape: shape, Color: AvatarColors[0]}
			svg1 := AgentAvatarSVG(av, mood)
			svg2 := AgentAvatarSVG(av, mood)
			if svg1 == nil || svg1 != svg2 {
				t.Fatalf("AgentAvatarSVG(%+v, %s) cache mismatch or nil", av, mood)
			}
		}
	}
	if fallbackSVG := AgentAvatarSVG(Avatar{}, AvatarMood("unknown")); fallbackSVG == nil {
		t.Fatal("AgentAvatarSVG fallback returned nil")
	}

	// 验证新增图标 Bot 与 Shuffle 解析有效。
	if icons.Bot == nil || len(icons.Bot.Unsupported()) > 0 {
		t.Fatalf("icons.Bot invalid: nil=%v unsupported=%v", icons.Bot == nil, icons.Bot.Unsupported())
	}
	if icons.Shuffle == nil || len(icons.Shuffle.Unsupported()) > 0 {
		t.Fatalf("icons.Shuffle invalid: nil=%v unsupported=%v", icons.Shuffle == nil, icons.Shuffle.Unsupported())
	}
}

func TestAgentAvatarRendersInLightAndDarkThemes(t *testing.T) {
	moods := []AvatarMood{
		AvatarMoodIdle,
		AvatarMoodWorking,
		AvatarMoodWaiting,
		AvatarMoodDone,
		AvatarMoodFailed,
		AvatarMoodStopped,
	}
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				ui.Row().Style(s.Padding(12), s.Gap(8)).Children(func() {
					for i, mood := range moods {
						av := Avatar{Shape: AvatarShapes[i], Color: AvatarColors[i]}
						size := float32(16 + i*4)
						AgentAvatar(av, size, mood)
					}
				})
			})
		}, 480, 120)
		tester.Frame()
		assertCleanReactive(t, tester)
	}
}

func TestUI08DistinctAvatarVariantAvoidsColorCollision(t *testing.T) {
	base := Avatar{Shape: "squircle", Color: "blue"}
	if got := DistinctAvatarVariant(base, 0); got != base {
		t.Fatalf("slot=0 应保持角色默认头像，want=%+v got=%+v", base, got)
	}
	seenColors := map[AvatarColor]bool{}
	for slot := 0; slot < len(AvatarColors); slot++ {
		got := DistinctAvatarVariant(base, slot)
		if got.Shape != base.Shape {
			t.Fatalf("slot=%d 应保留同角色家族形状 %q，got=%q", slot, base.Shape, got.Shape)
		}
		if seenColors[got.Color] {
			t.Fatalf("slot=%d 颜料色撞色：%q（已用=%v）", slot, got.Color, seenColors)
		}
		seenColors[got.Color] = true
	}
}

func TestMascotVariantMappingLegacyCompatAndPickerInteraction(t *testing.T) {
	// 1. 校验 4 大家族规范持久化格式可无损解析。
	for _, sh := range MascotShapes {
		raw := string(sh) + "-violet"
		av, ok := ParseAvatar(raw)
		if !ok || av.Shape != sh || av.Color != "violet" {
			t.Fatalf("ParseAvatar(%q) = (%+v, %v), want valid", raw, av, ok)
		}
		if gotShape := CanonicalShapeForVariant(MascotVariantForShape(sh)); gotShape != sh {
			t.Fatalf("CanonicalShapeForVariant(MascotVariantForShape(%q)) = %q", sh, gotShape)
		}
	}

	// 2. 校验 8 个历史内置旧形状均确定性无损映射到规格书设计的 4 大家族。
	legacyExpect := map[AvatarShape]mascot.Variant{
		"circle":   mascot.VariantPebble,
		"blob":     mascot.VariantPebble,
		"drop":     mascot.VariantGhost,
		"triangle": mascot.VariantGhost,
		"cloud":    mascot.VariantCube,
		"hexagon":  mascot.VariantCube,
		"squircle": mascot.VariantPixel,
		"pill":     mascot.VariantPixel,
	}
	for sh, want := range legacyExpect {
		if got := MascotVariantForShape(sh); got != want {
			t.Fatalf("legacy shape %q -> %q, want %q", sh, got, want)
		}
	}

	// 3. 校验 FreshMascotAvatarRand 返回 4 大家族规范形状且均衡避开已用色。
	taken := []Avatar{
		{Shape: "pebble", Color: "blue"},
		{Shape: "ghost", Color: "green"},
		{Shape: "cube", Color: "violet"},
	}
	picked := FreshMascotAvatarRand(taken, func(int) int { return 0 })
	if MascotVariantForShape(picked.Shape) != mascot.VariantPixel {
		t.Fatalf("当其余 3 家族已占 1 个时应优先均衡挑选 pixel 家族，got=%+v", picked)
	}
	if picked.Color == "blue" || picked.Color == "green" || picked.Color == "violet" {
		t.Fatalf("FreshMascotAvatarRand 不应复用已占颜色，got=%+v", picked)
	}

	// 4. 校验 MascotPicker 渲染 4 大家族、16 色与 7 态预览并响应点击切换。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	previewSig := ui.NewSignal(mascot.StateIdle)
	var selected Avatar
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			MascotPicker(MascotPickerSpec{
				Key:        "test-picker",
				Current:    Avatar{Shape: "pebble", Color: "blue"},
				PreviewSig: previewSig,
				Labels: MascotPickerLabels{
					ShapesTitle: "形状", ColorsTitle: "颜色", PreviewTitle: "多态表情预览",
					FamilyName: func(v mascot.Variant) string { return string(v) },
					ColorName:  func(c AvatarColor) string { return string(c) },
					StateName:  func(st mascot.State) string { return string(st) },
				},
				OnSelect: func(av Avatar) { selected = av },
			})
		})
	}, 360, 420)
	tt.Frame()
	if err := tt.Click("thinking"); err != nil {
		t.Fatalf("点击预览态 thinking 失败: %v", err)
	}
	tt.Frame()
	if previewSig.Peek() != mascot.StateThinking {
		t.Fatalf("预览态应切换为 thinking，got=%q", previewSig.Peek())
	}
	if err := tt.Click("cube"); err != nil {
		t.Fatalf("点击家族 cube 失败: %v", err)
	}
	tt.Frame()
	if selected != (Avatar{Shape: "cube", Color: "blue"}) {
		t.Fatalf("点击 cube 家族应回调 cube-blue，got=%+v", selected)
	}
	assertCleanReactive(t, tt)
}

func TestDesaturateHex(t *testing.T) {
	cases := []struct {
		hex  string
		sat  float64
		want string
	}{
		{"#ff0000", 0.25, "#682929"},
		{"  #339CFF  ", 1, "#339cff"},
		{"339cff", 0, "#8d8d8d"},
		{"#abc", 0.25, "#abc"},
		{"", 0.25, ""},
		{"#zzzzzz", 0.25, "#zzzzzz"},
		{"#12345678", 0.25, "#12345678"},
	}
	for _, tc := range cases {
		if got := desaturateHex(tc.hex, tc.sat); got != tc.want {
			t.Fatalf("desaturateHex(%q, %v) = %q, want %q", tc.hex, tc.sat, got, tc.want)
		}
	}
}
