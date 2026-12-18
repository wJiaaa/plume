package nativeslots

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestMentionedIDsOrderLongestAndBoundaries(t *testing.T) {
	ms := []uischema.ComposerMention{
		{ID: "bob", Label: "Bob"}, {ID: "bobby", Label: "Bobby"}, {ID: "xm", Label: "小明"}, {ID: "all", Label: "所有人"},
	}
	cases := []struct {
		text string
		want []string
	}{
		{"没有提到谁", []string{}},
		{"@Bobby 和 @Bob 看看", []string{"bobby", "bob"}},
		{"@小明你好 @Bob @小明", []string{"xm", "bob"}},
		{"发到 a@Bob.com", []string{}},
		{"@Bobcat 不是 Bob", []string{}},
		{"(@Bob)、@所有人", []string{"bob", "all"}},
	}
	for _, c := range cases {
		if got := mentionedIDs(c.text, ms); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("mentionedIDs(%q) = %#v, want %#v", c.text, got, c.want)
		}
	}
}

type pageComposerEnv struct {
	t       *testing.T
	tt      *ui.Tester
	st      *pluginsurface.State
	events  []uischema.ActionEvent
	errs    []error
	fail    error
	rev     uint64
	mounted *ui.Signal[bool]
	drafts  *ComposerDrafts
}

func newPageComposerEnv(t *testing.T) *pageComposerEnv {
	e := &pageComposerEnv{t: t, mounted: ui.NewSignal(true), drafts: &ComposerDrafts{}}
	e.st = pluginsurface.NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		if e.fail != nil {
			return e.fail
		}
		e.events = append(e.events, ev)
		return nil
	})
	e.publish(false, "openai/gpt-5")
	models := func() []modelpicker.Option {
		return []modelpicker.Option{
			{ID: "openai/gpt-5", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
			{ID: "anthropic/claude-opus", ModelID: "claude-opus", Name: "Claude Opus", Provider: "Anthropic"},
		}
	}
	pal := theme.Compute(false, s.Color{}, 50)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)
	e.tt = ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Show(e.mounted.Get, func() {
			ui.Column().Style(s.Width(800), s.Height(560), s.Justify(s.End)).Children(func() {
				BuildPageComposer("pc", "com.example.agents", "composer", PageComposerHost{
					Surfaces: e.st, Models: models, Drafts: e.drafts,
					OnError: func(err error) { e.errs = append(e.errs, err) },
				})
			})
		})
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}, ReduceMotion: true})
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e
}

func (e *pageComposerEnv) publish(busy bool, current string) {
	e.rev++
	e.st.SetSurfaces([]pluginsurface.Surface{{
		Owner: "com.example.agents", Generation: "g1", SurfaceID: "ext:com.example.agents:composer", SlotID: "composer",
		Revision: e.rev,
		Document: uischema.Document{SchemaVersion: 2, ID: "composer", Slot: uischema.SlotPageComposer, Composer: &uischema.ComposerSpec{
			SubmitAction: "send", StopAction: "stop", Placeholder: "给团队发消息", Busy: busy,
			Mentions: []uischema.ComposerMention{{ID: "bob", Label: "Bob", Subtitle: "代码审查"}, {ID: "xm", Label: "小明"}},
			Model:    &uischema.ComposerModel{Current: current, DefaultLabel: "跟随群设置"},
		}},
	}})
}

func (e *pageComposerEnv) settle() {
	for range 3 {
		e.tt.Frame()
	}
}

func (e *pageComposerEnv) typeAndSend(text string) {
	e.t.Helper()
	if err := e.tt.Focus("给团队发消息"); err != nil {
		e.t.Fatal(err)
	}
	e.tt.Type(text)
	e.settle()
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
}

// lastSend 解出最近一次发送动作的文字、提到的候选和模型。
func (e *pageComposerEnv) lastSend() (text string, mentions []string, model string) {
	e.t.Helper()
	if len(e.events) == 0 {
		e.t.Fatalf("还没有派发任何动作, errs=%v", e.errs)
	}
	ev := e.events[len(e.events)-1]
	if ev.ActionID != "send" || ev.DocumentID != "composer" || ev.Slot != uischema.SlotPageComposer || ev.Revision != e.rev {
		e.t.Fatalf("发送动作应指向最新修订的输入框文档: %+v", ev)
	}
	for k, dst := range map[string]any{"text": &text, "mentions": &mentions, "model": &model} {
		if err := json.Unmarshal(ev.Values[k], dst); err != nil {
			e.t.Fatalf("解析 %s 失败: %v (%s)", k, err, ev.Values[k])
		}
	}
	return text, mentions, model
}

func TestPageComposerSendModelStopErrorAndDrafts(t *testing.T) {
	e := newPageComposerEnv(t)

	// 1. 发送：文字去首尾空白，@ 到的候选按出现顺序给出，模型跟随插件声明的当前值，发送后清空草稿。
	e.typeAndSend("  请 @Bob 和 @小明 看看  ")
	text, mentions, model := e.lastSend()
	if text != "请 @Bob 和 @小明 看看" || !slices.Equal(mentions, []string{"bob", "xm"}) || model != "openai/gpt-5" {
		t.Fatalf("发送内容不符: text=%q mentions=%v model=%q", text, mentions, model)
	}
	if got := e.drafts.load("ext:com.example.agents:composer"); got != "" {
		t.Fatalf("没有保存过草稿时不应有残留: %q", got)
	}

	// 2. 换模型：点模型胶囊选另一个模型，下一条消息带上新模型。
	if err := e.tt.Click("GPT-5"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	if err := e.tt.Click("Claude Opus"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	e.typeAndSend("换个模型再来")
	if _, _, model = e.lastSend(); model != "anthropic/claude-opus" {
		t.Fatalf("应带上框里另选的模型, got %q", model)
	}

	// 3. 插件改了当前模型（这里改为跟随默认）时，框里的选择跟着重置。
	e.publish(false, "")
	e.settle()
	if _, ok := e.tt.Find("跟随群设置"); !ok {
		t.Fatal("跟随默认时模型胶囊应显示插件给的默认文案")
	}
	e.typeAndSend("第三条")
	if _, _, model = e.lastSend(); model != "" {
		t.Fatalf("插件改为跟随默认后应发送空模型, got %q", model)
	}

	// 4. 插件忙时空草稿显示停止键，点击派发停止动作且不带任何值。
	e.publish(true, "")
	e.settle()
	if err := e.tt.Click("停止"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	if ev := e.events[len(e.events)-1]; ev.ActionID != "stop" || len(ev.Values) != 0 {
		t.Fatalf("停止动作不符: %+v", ev)
	}

	// 5. 派发失败：提示错误并保留草稿。
	e.fail = errors.New("plugin busy")
	before := len(e.events)
	e.typeAndSend("发不出去")
	if len(e.errs) != 1 || len(e.events) != before {
		t.Fatalf("派发失败应只报一次错且不记为已发送: errs=%v", e.errs)
	}
	e.fail = nil

	// 6. 离开页面时保存草稿，回来后原样恢复并可直接发送。
	e.mounted.Set(false)
	e.settle()
	if got := e.drafts.load("ext:com.example.agents:composer"); got != "发不出去" {
		t.Fatalf("离开页面应保存草稿, got %q", got)
	}
	e.mounted.Set(true)
	e.settle()
	if err := e.tt.Focus("给团队发消息"); err != nil {
		t.Fatal(err)
	}
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if text, _, _ = e.lastSend(); text != "发不出去" {
		t.Fatalf("恢复的草稿应能直接发送, got %q", text)
	}

	// 7. 插件撤下文档后输入框消失。
	e.st.SetSurfaces(nil)
	e.settle()
	if _, ok := e.tt.Find("给团队发消息"); ok {
		t.Fatal("文档撤下后不应再画输入框")
	}
	if got := e.tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := e.tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
}
