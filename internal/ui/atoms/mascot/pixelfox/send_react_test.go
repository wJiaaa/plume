// send_react_test.go 验证 8 类发送内容本地分类、连续同类变体、关键帧区分度以及减弱动态效果下的静坐与静态表情切换。

package pixelfox

import (
	"strings"
	"testing"
)

func TestClassifySendEightCategories(t *testing.T) {
	longZh := strings.Repeat("今天想请你帮忙整理这份项目设计文档并梳理核心架构边界与测试方案。", 28) // > 800 字
	longEn := strings.Repeat("Please summarize this architecture document and outline the key tradeoffs. ", 14)

	cases := []struct {
		name string
		in   SendInput
		want SendCategory
	}{
		{"zh-praise", SendInput{Text: "谢谢，太棒了"}, SendKindPraise},
		{"zh-error", SendInput{Text: "报错了 panic: nil"}, SendKindError},
		{"zh-question", SendInput{Text: "这是什么？"}, SendKindQuestion},
		{"zh-code", SendInput{Text: "func add(a, b int) int {\n\treturn a + b\n}"}, SendKindCode},
		{"zh-long", SendInput{Text: longZh}, SendKindLong},
		{"zh-image-only", SendInput{Text: "", ImageCount: 1, AttachmentCount: 1}, SendKindAttachment},
		{"zh-short", SendInput{Text: "嗯"}, SendKindShort},
		{"zh-other", SendInput{Text: "帮我写个脚本"}, SendKindOther},
		{"en-praise", SendInput{Text: "Thanks, that looks awesome!"}, SendKindPraise},
		{"en-error", SendInput{Text: "Getting runtime error and crash, help me"}, SendKindError},
		{"en-question", SendInput{Text: "What does this flag do?"}, SendKindQuestion},
		{"en-code", SendInput{Text: "const fn = (x) => x * 2;"}, SendKindCode},
		{"en-long", SendInput{Text: longEn}, SendKindLong},
		{"en-attachment", SendInput{Text: "Please check this screenshot", ImageCount: 1, AttachmentCount: 1}, SendKindAttachment},
		{"en-short", SendInput{Text: "ok"}, SendKindShort},
		{"en-other", SendInput{Text: "Draft a release checklist for tomorrow"}, SendKindOther},
	}

	stuffed := strings.Repeat("今天想请你帮忙看看这份文档里提到的代码，还有什么地方要改。", 28)
	cases = append(cases, []struct {
		name string
		in   SendInput
		want SendCategory
	}{
		{"long-with-keywords", SendInput{Text: stuffed}, SendKindLong},
		{"200-runes-not-long", SendInput{Text: strings.Repeat("字", 200)}, SendKindOther},
		{"201-runes-long", SendInput{Text: strings.Repeat("字", 201)}, SendKindLong},
		{"debug-is-not-bug", SendInput{Text: "debug this"}, SendKindOther},
		{"greater-is-not-great", SendInput{Text: "make the gap greater"}, SendKindOther},
		{"question-word-without-mark", SendInput{Text: "告诉我为什么天是蓝的"}, SendKindOther},
		{"bare-question-mark", SendInput{Text: "?"}, SendKindQuestion},
		{"question-beats-praise-word", SendInput{Text: "你喜欢什么颜色？"}, SendKindQuestion},
		{"code-with-error-inside", SendInput{Text: "```go\nreturn errors.New(\"error\")\n```"}, SendKindCode},
		{"error-with-code", SendInput{Text: "这段报错了\n```go\nfmt.Println(1)\n```"}, SendKindError},
		{"xingbuxing-is-not-error", SendInput{Text: "你看这样行不行"}, SendKindOther},
		{"not-pretty-is-not-praise", SendInput{Text: "这个按钮不好看"}, SendKindOther},
	}...)

	seen := map[SendCategory]bool{}
	for _, tc := range cases {
		got := ClassifySend(tc.in)
		if got != tc.want {
			t.Errorf("%s: ClassifySend(%+v) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
		// 同一句话多次调用结果必须完全稳定。
		for i := 0; i < 5; i++ {
			if again := ClassifySend(tc.in); again != got {
				t.Fatalf("%s: ClassifySend 结果不稳定: %q vs %q", tc.name, got, again)
			}
		}
		seen[got] = true
	}
	if len(seen) != 8 {
		t.Fatalf("应覆盖全部 8 个发送分类，实际=%d (%v)", len(seen), seen)
	}
}

func TestSendMessageConsecutiveVariationAndDistinctKeyframes(t *testing.T) {
	longText := strings.Repeat("这是一段用于测试八百字长文反应分类的中文正文内容示例。", 35)
	inputs := []struct {
		kind SendCategory
		in   SendInput
	}{
		{SendKindPraise, SendInput{Text: "谢谢，太棒了"}},
		{SendKindError, SendInput{Text: "报错了 panic: nil"}},
		{SendKindQuestion, SendInput{Text: "这是什么？"}},
		{SendKindCode, SendInput{Text: "func main() {\n\tfmt.Println(\"hi\")\n}"}},
		{SendKindLong, SendInput{Text: longText}},
		{SendKindAttachment, SendInput{Text: "", ImageCount: 1, AttachmentCount: 1}},
		{SendKindShort, SendInput{Text: "嗯"}},
		{SendKindOther, SendInput{Text: "帮我写个脚本"}},
	}

	// 1. 连续两次同类发送必须触发不同反应动作。
	for _, item := range inputs {
		c := NewController(WithSeed(7))
		k1, act1 := c.SendMessageInput(item.in)
		if k1 != item.kind || act1 == "" {
			t.Fatalf("%s 首次发送返回异常: kind=%q act=%q", item.kind, k1, act1)
		}
		c.Step(0.1)
		k2, act2 := c.SendMessageInput(item.in)
		if k2 != item.kind || act2 == "" {
			t.Fatalf("%s 第二次发送返回异常: kind=%q act=%q", item.kind, k2, act2)
		}
		if act1 == act2 {
			t.Fatalf("类别 %s 连续两次发送反应未变化: 均为 %q", item.kind, act1)
		}
	}

	// 2. 八类首次发送在 0.25s 关键帧应有各自不同的动作且渲染画面两两可区分。
	type snap struct {
		kind SendCategory
		act  string
		sig  uint64
		pose Pose
	}
	snaps := make([]snap, 0, len(inputs))
	seenAct := map[string]SendCategory{}
	for _, item := range inputs {
		c := NewController(WithSeed(7))
		_, act := c.SendMessageInput(item.in)
		if prev, dup := seenAct[act]; dup {
			t.Fatalf("类别 %s 与 %s 首选动作撞车: %q", item.kind, prev, act)
		}
		seenAct[act] = item.kind
		for i := 0; i < 15; i++ { // 0.25s，位于 0.6s 告别窗口内
			c.Step(1.0 / 60.0)
		}
		snaps = append(snaps, snap{
			kind: item.kind,
			act:  act,
			sig:  c.VisualSignature(),
			pose: c.Pose(),
		})
	}
	for i := 0; i < len(snaps); i++ {
		for j := i + 1; j < len(snaps); j++ {
			if snaps[i].sig == snaps[j].sig {
				t.Fatalf("类别 %s(%s) 与 %s(%s) 在 0.25s 关键帧视觉签名完全相同",
					snaps[i].kind, snaps[i].act, snaps[j].kind, snaps[j].act)
			}
		}
	}
}

func TestReducedMotionStaticSitAndExpressionSwap(t *testing.T) {
	c := NewController(WithSeed(7))
	c.SetReducedMotion(true)
	if !c.ReducedMotion() {
		t.Fatal("SetReducedMotion(true) 后 ReducedMotion() 应为 true")
	}
	if c.NeedsContinuousFrame() {
		t.Fatal("减弱动态效果开启后静坐不应请求连续动画帧")
	}
	restSig := c.VisualSignature()
	restPose := c.Pose()

	// 静置 60 秒：不主动玩耍、不眨眼、不摇尾、不产生过程帧变化。
	for i := 0; i < 600; i++ {
		c.Step(0.1)
		if c.NeedsContinuousFrame() {
			t.Fatalf("静置第 %d 步不应请求连续动画帧", i)
		}
		if act, _ := c.Action(); act != "" {
			t.Fatalf("减弱动态效果下不应触发主动闲时动作 %q", act)
		}
		if c.VisualSignature() != restSig {
			t.Fatalf("减弱动态效果下静坐第 %d 步不应改变画面: pose=%+v", i, c.Pose())
		}
	}

	// 发送消息：不播过程动画，但表情立刻切换，且仍不需要连续帧、不产生粒子或跳跃高度。
	kind, _ := c.SendMessageInput(SendInput{Text: "谢谢，太棒了"})
	if kind != SendKindPraise {
		t.Fatalf("发送分类错误: got=%q", kind)
	}
	if c.NeedsContinuousFrame() {
		t.Fatal("减弱动态效果下发送反应不应请求连续动画帧")
	}
	if _, _, h := c.Pos(); h != 0 {
		t.Fatalf("减弱动态效果下发送反应不应跳跃离地: h=%v", h)
	}
	if len(c.Particles()) != 0 {
		t.Fatalf("减弱动态效果下发送反应不应发射粒子: got=%d", len(c.Particles()))
	}
	if c.VisualSignature() == restSig || c.Pose() == restPose {
		t.Fatalf("减弱动态效果下发送反应必须改变表情: pose=%+v", c.Pose())
	}

	// 恢复静坐姿势。
	c.RestoreReducedPose()
	if c.VisualSignature() != restSig || c.Pose() != restPose {
		t.Fatalf("RestoreReducedPose 后应回到静坐姿态: got=%+v want=%+v", c.Pose(), restPose)
	}
}
