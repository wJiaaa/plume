// page_composer.go 在外部插件独立页底部画基座共用输入框（page_composer 槽位），核心入口为 BuildPageComposer。
// 插件只发布发送/停止动作、占位文案、@ 候选和模型，输入、@ 弹层、模型选择和发送键都由宿主画；
// 发送时把文字、提到的候选和所选模型一起交给插件，插件不用自己写输入框。
package nativeslots

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PageComposerHost 是页底输入框用到的宿主能力。Drafts 为 nil 时草稿只在页面打开期间保留。
type PageComposerHost struct {
	Surfaces *pluginsurface.State
	Models   func() []modelpicker.Option
	Drafts   *ComposerDrafts
	OnError  func(err error)
}

// ComposerDrafts 保存各独立页输入框没发出去的草稿，离开页面再回来时原样恢复。只在主 UI 线程读写。
type ComposerDrafts struct{ m map[string]string }

func (d *ComposerDrafts) load(key string) string {
	if d == nil {
		return ""
	}
	return d.m[key]
}

func (d *ComposerDrafts) save(key, text string) {
	if d == nil {
		return
	}
	if strings.TrimSpace(text) == "" {
		delete(d.m, key)
		return
	}
	if d.m == nil {
		d.m = map[string]string{}
	}
	d.m[key] = text
}

// composerDoc 是插件当前发布的输入框声明，只在声明内容变化时触发重画。
type composerDoc struct {
	ok   bool
	spec uischema.ComposerSpec
}

func sameComposerDoc(a, b composerDoc) bool {
	if a.ok != b.ok || a.spec.SubmitAction != b.spec.SubmitAction || a.spec.StopAction != b.spec.StopAction ||
		a.spec.Placeholder != b.spec.Placeholder || a.spec.Busy != b.spec.Busy || !slices.Equal(a.spec.Mentions, b.spec.Mentions) {
		return false
	}
	if (a.spec.Model == nil) != (b.spec.Model == nil) {
		return false
	}
	return a.spec.Model == nil || *a.spec.Model == *b.spec.Model
}

// BuildPageComposer 在插件发布 page_composer 文档后画输入框，文档撤下时不画。
// key 区分同一页面的不同挂载位置；pluginID 与 slotID 定位插件发布的文档。
func BuildPageComposer(key, pluginID, slotID string, host PageComposerHost) {
	if host.Surfaces == nil || pluginID == "" || slotID == "" {
		return
	}
	doc := ui.NewMemoFunc(func() composerDoc {
		_ = host.Surfaces.Rev()
		surf, ok := host.Surfaces.PageComposerSurface(pluginID, slotID)
		if !ok || surf.Document.Composer == nil {
			return composerDoc{}
		}
		return composerDoc{ok: true, spec: *surf.Document.Composer}
	}, sameComposerDoc)
	draftKey := SurfaceKey(pluginID, slotID)
	draft := ui.NewSignal(host.Drafts.load(draftKey))
	ui.OnCleanup(func() { host.Drafts.save(draftKey, draft.Peek()) })
	pc := &pageComposer{key: key, pluginID: pluginID, slotID: slotID, host: host, doc: doc, draft: draft}
	ui.Show(func() bool { return doc.Get().ok }, pc.build)
}

type pageComposer struct {
	key, pluginID, slotID string
	host                  PageComposerHost
	doc                   *ui.Memo[composerDoc]
	draft                 *ui.Signal[string]
	picked                *ui.Signal[string]
	picker                modelpicker.State
}

func (pc *pageComposer) build() {
	// 插件改了默认模型就跟着换；用户在框里另选的模型保留到插件下一次改为止。
	pc.picked = ui.NewSignal("")
	ui.Watch(func() string {
		if m := pc.doc.Get().spec.Model; m != nil {
			return m.Current
		}
		return ""
	}, func(cur, _ string) { pc.picked.Set(cur) })
	placeholder := func() string { return cmp.Or(pc.doc.Get().spec.Placeholder, locales.CommonMessagePlaceholder()) }
	ui.Column().Key(pc.key+"-wrap").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(0, theme.Space24, theme.Space16, theme.Space24),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(kit.ContentMaxWidth)).Children(func() {
			composer.View(composer.Spec{
				Key:           pc.key,
				Value:         pc.draft,
				Label:         placeholder,
				Placeholder:   placeholder,
				Leading:       pc.buildModel,
				Mentions:      pc.mentions,
				MentionsLabel: locales.CommonMentionCandidates,
				Running: func() bool {
					d := pc.doc.Get()
					return d.spec.Busy && d.spec.StopAction != ""
				},
				OnSend:    pc.send,
				OnStop:    pc.stop,
				SendLabel: locales.CommonSend,
				StopLabel: locales.CommonStop,
				Reduced:   theme.Reduced(),
			})
		})
	})
}

// buildModel 在工具栏左侧画模型胶囊；插件没声明模型时不画。
func (pc *pageComposer) buildModel() {
	ui.Show(func() bool { return pc.doc.Get().spec.Model != nil }, func() {
		followDefault := func() string {
			if m := pc.doc.Get().spec.Model; m != nil && m.DefaultLabel != "" {
				return m.DefaultLabel
			}
			return locales.CommonFollowDefaultModel()
		}
		options := func() []modelpicker.Option {
			if pc.host.Models != nil {
				return pc.host.Models()
			}
			return nil
		}
		modelpicker.BuildCompactTrigger(&pc.picker, modelpicker.TriggerSpec{
			Key: pc.key + "-model", SelectedID: pc.picked.Get, Options: options, FollowDefaultLabel: followDefault,
		})
		modelpicker.BuildPopover(&pc.picker, modelpicker.Spec{
			Key: pc.key + "-model-pop", PlainRowLabel: true, SelectedID: pc.picked.Get, Options: options,
			FollowDefaultLabel: followDefault, Placement: overlay.PlacementTop, Align: overlay.AlignStart,
			Reduced:  ui.Untrack(theme.Reduced()),
			OnSelect: func(id string) { pc.picked.Set(strings.TrimSpace(id)) },
		})
	})
}

// mentions 返回名字与查询匹配的候选，名字以查询开头的排前面。
func (pc *pageComposer) mentions(query string) []composer.MentionItem {
	q := strings.ToLower(query)
	var head, rest []composer.MentionItem
	for _, m := range ui.Untrack(pc.doc.Get).spec.Mentions {
		it := composer.MentionItem{Key: m.ID, Name: m.Label, Description: m.Subtitle}
		if icon, ok := icons.Lookup(m.Icon); ok {
			it.Icon = icon
		}
		switch name := strings.ToLower(m.Label); {
		case strings.HasPrefix(name, q):
			head = append(head, it)
		case strings.Contains(name, q):
			rest = append(rest, it)
		}
	}
	return append(head, rest...)
}

// send 取插件最新发布的文档提交，失败时保留草稿并提示原因。
func (pc *pageComposer) send() {
	text := strings.TrimSpace(pc.draft.Peek())
	surf, ok := pc.host.Surfaces.PageComposerSurface(pc.pluginID, pc.slotID)
	if text == "" || !ok || surf.Document.Composer == nil {
		return
	}
	spec := surf.Document.Composer
	values := map[string]json.RawMessage{}
	put := func(k string, v any) {
		if raw, err := json.Marshal(v); err == nil {
			values[k] = raw
		}
	}
	put("text", text)
	if len(spec.Mentions) > 0 {
		put("mentions", mentionedIDs(text, spec.Mentions))
	}
	if spec.Model != nil {
		put("model", pc.picked.Peek())
	}
	if err := pc.host.Surfaces.SubmitComposerAction(surf, spec.SubmitAction, values); err != nil {
		pc.reportError(err)
		return
	}
	pc.draft.Set("")
}

func (pc *pageComposer) stop() {
	surf, ok := pc.host.Surfaces.PageComposerSurface(pc.pluginID, pc.slotID)
	if !ok || surf.Document.Composer == nil || surf.Document.Composer.StopAction == "" {
		return
	}
	if err := pc.host.Surfaces.SubmitComposerAction(surf, surf.Document.Composer.StopAction, nil); err != nil {
		pc.reportError(err)
	}
}

func (pc *pageComposer) reportError(err error) {
	if pc.host.OnError != nil {
		pc.host.OnError(fmt.Errorf("page composer %s: %w", pc.slotID, err))
	}
}

// mentionedIDs 按第一次出现的顺序找出文字里「@名字」提到的候选，同一处优先认最长的名字；
// 「@」前紧跟英文字母或数字（如邮箱）不算，英文名后面紧跟字母或数字说明是另一个词，也不算。
func mentionedIDs(text string, mentions []uischema.ComposerMention) []string {
	out := []string{}
	if !strings.Contains(text, "@") {
		return out
	}
	byLen := slices.Clone(mentions)
	slices.SortStableFunc(byLen, func(a, b uischema.ComposerMention) int { return len(b.Label) - len(a.Label) })
	for i := 0; i < len(text); i++ {
		if text[i] != '@' || (i > 0 && isASCIIWordByte(text[i-1])) {
			continue
		}
		for _, m := range byLen {
			end := i + 1 + len(m.Label)
			if m.Label == "" || !strings.HasPrefix(text[i+1:], m.Label) ||
				(end < len(text) && isASCIIWordByte(text[end-1]) && isASCIIWordByte(text[end])) {
				continue
			}
			if !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
			i = end - 1
			break
		}
	}
	return out
}

func isASCIIWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
