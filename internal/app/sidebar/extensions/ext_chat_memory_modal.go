// ext_chat_memory_modal.go 渲染上下文用量弹层中点击「记忆文件」打开的只读查看抽屉/弹窗：
// 展示记忆类型徽标、完整文件路径、最后进入提示词时间、字符数统计与只读 Markdown/文本正文。
package extensions

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	maxMemoryPreviewLines = 800
	maxMemoryPreviewBytes = 128 * 1024
)

// MemoryModalHost 向记忆文件只读预览弹窗注入外部打开与复制回调（零 *state.App 耦合）。
type MemoryModalHost struct {
	Revision   *ui.Signal[uint64]
	Labels     Labels
	Icons      Icons
	OnOpenPath func(path string) error
	OnCopyText func(text string)
}

type bridgeKey[K comparable] struct {
	ctx *ui.Context
	key K
}

type stateBridge[K comparable, V any] struct {
	m sync.Map // map[bridgeKey[K]]*bridgeEntry[V]（零互斥锁，按 ui.Context 与状态指针隔离）
}

type bridgeEntry[V any] struct {
	val  V
	refs int
}

func (b *stateBridge[K, V]) acquire(key K, initFn func() V) V {
	bk := bridgeKey[K]{ctx: ui.Current(), key: key}
	var ent *bridgeEntry[V]
	if raw, ok := b.m.Load(bk); ok {
		ent = raw.(*bridgeEntry[V])
	} else {
		cand := &bridgeEntry[V]{val: initFn()}
		actual, _ := b.m.LoadOrStore(bk, cand)
		ent = actual.(*bridgeEntry[V])
	}
	ent.refs++
	ui.OnCleanup(func() {
		ent.refs--
		if ent.refs <= 0 {
			b.m.CompareAndDelete(bk, ent)
		}
	})
	return ent.val
}

func (b *stateBridge[K, V]) forEach(key K, fn func(V)) {
	var list []V
	b.m.Range(func(k, v any) bool {
		if k.(bridgeKey[K]).key == key {
			list = append(list, v.(*bridgeEntry[V]).val)
		}
		return true
	})
	for _, v := range list {
		fn(v)
	}
}

type memoryModalSignals struct {
	st   *stateext.MemoryPreviewState
	open *ui.Signal[bool]
	rev  *ui.Signal[uint64]
}

var memModalBridge stateBridge[*stateext.MemoryPreviewState, *memoryModalSignals]

func acquireMemoryModalSignals(st *stateext.MemoryPreviewState) *memoryModalSignals {
	return memModalBridge.acquire(st, func() *memoryModalSignals {
		return &memoryModalSignals{st: st, open: ui.NewSignal(st.Open), rev: ui.NewSignal[uint64](0)}
	})
}

func (m *memoryModalSignals) sync() {
	if m == nil || m.st == nil {
		return
	}
	m.open.Set(m.st.Open)
	m.rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncMemoryPreviewState 在外部宿主打开、关闭或更新 MemoryPreviewState 后同步推送至只读预览弹窗。
func SyncMemoryPreviewState(st *stateext.MemoryPreviewState) {
	if st != nil {
		memModalBridge.forEach(st, func(sig *memoryModalSignals) { sig.sync() })
	}
}

// BuildMemoryFileModal 渲染只读记忆文件查看弹窗（零 PressedOutside 冲突）。
func BuildMemoryFileModal(p theme.Palette, st *stateext.MemoryPreviewState, host MemoryModalHost) {
	if st == nil {
		return
	}
	sig := acquireMemoryModalSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	ui.Show(sig.open, func() {
		overlay.ModalDialog(p, overlay.ModalDialogSpec{
			BackdropKey: "ext-mem-modal-backdrop",
			DialogKey:   "ext-mem-modal-dialog",
			Label:       st.Title,
			Width:       stateext.MemoryModalWidth,
			OnClose:     func() { st.Close(); sig.sync() },
			Body: func() {
				ui.Column().Key("ext-mem-modal-shell").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
					ui.Dynamic(func() {
						_ = sig.rev.Get()
						promptedText := lbl.MemoryNeverPrompt
						if ts := st.LastPromptedTime(); !ts.IsZero() {
							promptedText = formatTimestamp(ts)
						}

						ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
							ui.Icon(ic.Brain).Style(s.Width(16), s.Height(16), s.TextColor(p.Accent), s.NoShrink(true))
							ui.Text(st.Title).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							display.Badge(p, display.BadgeSpec{Text: memoryKindLabel(st.Kind), Tone: display.BadgeInfo})
							display.Badge(p, display.BadgeSpec{Text: lbl.MemoryReadOnly, Tone: display.BadgeNeutral, Outlined: true})
							action.IconButton(p, action.IconSpec{
								Key: "ext-mem-modal-x", Icon: ic.Close, Label: lbl.Close, Size: theme.HeightMD, IconSize: 14,
								OnClick: func() { st.Close(); sig.sync() },
							})
						})

						ui.Column().Key("ext-mem-meta").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space4), s.Radius(p.RBtn), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
							if st.Path != "" {
								ui.Text("文件路径："+st.Path).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
							}
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
								ui.Text("最后进入提示词时间："+promptedText).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.Ink))
								if st.Chars > 0 {
									ui.Textf("内容规模：%d 字符", st.Chars).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
								}
							})
						})

						if st.LoadError != "" {
							feedback.Banner(p, feedback.BannerSpec{
								Key: "ext-mem-err", Tone: feedback.BannerDanger, Icon: ic.Alert, Detail: st.LoadError,
							})
						}

						layout.NativeScroll(p, "ext-mem-scroll", st.ScrollState(), layout.NativeScrollOptions{
							MinHeight: 180, MaxHeight: 380, Grow: true, TopInset: 4, BottomInset: 4,
						}, func() {
							ui.Column().Key("ext-mem-content").Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space6)).Children(func() {
								if strings.TrimSpace(st.Content) == "" {
									ui.Text("该记忆文件当前为空。").Style(s.FontSize(theme.FontSmall), s.TextColor(p.InkFaint))
									return
								}
								lines, truncated := sliceMemoryPreviewLines(st.Content, maxMemoryPreviewLines, maxMemoryPreviewBytes)
								for i, line := range lines {
									buildMemoryReadOnlyLine(p, i, line)
								}
								if truncated {
									feedback.Banner(p, feedback.BannerSpec{
										Key: "ext-mem-truncated", Tone: feedback.BannerInfo, Icon: ic.Alert,
										Detail: fmt.Sprintf("内容较长，仅预览前 %d 行（上限 %d KiB）；请点击下方「%s」查看完整文件。", len(lines), maxMemoryPreviewBytes/1024, lbl.OpenExternal),
									})
								}
							})
						}).Style(s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft))

						ui.Row().Key("ext-mem-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
							if host.OnCopyText != nil && st.Content != "" {
								action.Button(p, action.ButtonSpec{
									Key: "ext-mem-copy", Label: lbl.Copy, Icon: ic.Copy, Tone: action.ToneOutline, Size: action.SizeMD,
									OnClick: func() { host.OnCopyText(st.Content) },
								})
							}
							if host.OnOpenPath != nil && st.Path != "" {
								action.Button(p, action.ButtonSpec{
									Key: "ext-mem-open-ext", Label: lbl.OpenExternal, Icon: ic.ExternalLink, Tone: action.ToneOutline, Size: action.SizeMD,
									OnClick: func() {
										if err := host.OnOpenPath(st.Path); err != nil {
											st.LoadError = err.Error()
											sig.sync()
										}
									},
								})
							}
							ui.Spacer()
							overlay.DialogActionButton(p, "ext-mem-close", lbl.Close, overlay.DialogToneSecondary, false, func() { st.Close(); sig.sync() })
						})
					})
				})
			},
		})
	})
}

// sliceMemoryPreviewLines 按最大行数与最大字节数安全截断记忆正文（不撕裂 UTF-8，且零全量扫描大文件）。
func sliceMemoryPreviewLines(content string, maxLines, maxBytes int) ([]string, bool) {
	if maxLines <= 0 {
		maxLines = maxMemoryPreviewLines
	}
	if maxBytes <= 0 {
		maxBytes = maxMemoryPreviewBytes
	}
	truncated := false
	src := content
	if len(src) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(src[cut]) {
			cut--
		}
		src = src[:cut]
		truncated = true
	}
	lines := make([]string, 0, min(maxLines, 64))
	rest := src
	for {
		if len(lines) >= maxLines {
			truncated = true
			break
		}
		idx := strings.IndexByte(rest, '\n')
		if idx < 0 {
			lines = append(lines, strings.TrimSuffix(rest, "\r"))
			break
		}
		lines = append(lines, strings.TrimSuffix(rest[:idx], "\r"))
		rest = rest[idx+1:]
	}
	return lines, truncated
}

func buildMemoryReadOnlyLine(p theme.Palette, idx int, line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		ui.Box().Key(fmt.Sprintf("ext-mem-ln-%d", idx)).Style(s.Height(theme.Space4))
		return
	}
	if strings.HasPrefix(trimmed, "#") {
		heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		ui.Text(heading).Style(s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightSemibold)), s.LineHeight(1.45), s.TextColor(p.Ink))
		return
	}
	ui.Text(line).Style(s.FontSize(theme.FontBody), s.LineHeight(1.55), s.TextColor(p.InkMuted))
}

func memoryKindLabel(kind string) string {
	switch kind {
	case "user":
		return "个人记忆"
	case "learned":
		return "项目经验"
	case "summary":
		return "自动摘要"
	default:
		return "记忆文件"
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if clean := strings.TrimSpace(v); clean != "" {
			return clean
		}
	}
	return ""
}

func mergeUniqueStrings(groups ...[]string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, grp := range groups {
		for _, raw := range grp {
			if clean := strings.TrimSpace(raw); clean != "" {
				if _, dup := seen[clean]; !dup {
					seen[clean] = struct{}{}
					out = append(out, clean)
				}
			}
		}
	}
	return out
}
