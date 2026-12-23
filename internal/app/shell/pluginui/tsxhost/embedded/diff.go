// diff.go 实现外部 TSX 插件通用的原生代码差异视图 <PlumeDiff>，复用 L2 diffstream、MyGo editor.DiffView 与嵌套滚动防穿透锁。
package embedded

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

const (
	maxPlumeDiffBytes      = 2 * 1024 * 1024
	defaultPlumeDiffHeight = float32(360)
	minPlumeDiffHeight     = float32(120)
	maxPlumeDiffHeight     = float32(1200)
	defaultPlumeDiffFont   = float32(12.5)
	minPlumeDiffFont       = float32(10)
	maxPlumeDiffFont       = float32(20)
	defaultPlumeDiffLineH  = float32(1.45)
	minPlumeDiffLineH      = float32(1.1)
	maxPlumeDiffLineH      = float32(2.2)
)

type plumeDiffProps struct {
	Key        string  `json:"key,omitempty"`
	Path       string  `json:"path,omitempty"`
	Patch      string  `json:"patch,omitempty"`
	OldText    string  `json:"oldText,omitempty"`
	NewText    string  `json:"newText,omitempty"`
	Split      bool    `json:"split,omitempty"`
	Wrap       bool    `json:"wrap,omitempty"`
	MaxHeight  float64 `json:"maxHeight,omitempty"`
	FontSize   float64 `json:"fontSize,omitempty"`
	LineHeight float64 `json:"lineHeight,omitempty"`
}

type plumeDiffContentKey struct {
	path    string
	patch   string
	oldText string
	newText string
}

type plumeDiffStyleKey struct {
	palette    theme.Palette
	split      bool
	wrap       bool
	fontSize   float32
	lineHeight float32
}

type plumeDiffMountKey struct {
	locale string
	rev    uint64
}

func mountPlumeDiff(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-diff")
	}
	pathFn := p.StringFunc("path")
	patchFn := p.StringFunc("patch")
	oldFn := p.StringFunc("oldText")
	newFn := p.StringFunc("newText")
	splitFn := p.BoolFunc("split", false)
	wrapFn := p.BoolFunc("wrap", false)
	maxHeightFn := p.FloatFunc("maxHeight", float64(defaultPlumeDiffHeight))
	fontSizeFn := p.FloatFunc("fontSize", float64(defaultPlumeDiffFont))
	lineHeightFn := p.FloatFunc("lineHeight", float64(defaultPlumeDiffLineH))

	r := theme.Reader()
	contentMemo := ui.NewMemo(func() plumeDiffContentKey {
		return plumeDiffContentKey{
			path:    strings.TrimSpace(pathFn()),
			patch:   patchFn(),
			oldText: oldFn(),
			newText: newFn(),
		}
	})

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.Overflow(s.Clip))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(contentMemo.Get, func(ck plumeDiffContentKey) {
			ds := buildPlumeDiffState(ck)
			if ds == nil {
				return
			}
			applyStyle := func(st plumeDiffStyleKey) {
				if st.split {
					ds.Layout = editor.DiffSplit
				} else {
					ds.Layout = editor.DiffUnified
				}
				ds.Wrap = st.wrap
				ds.Theme = resolvePlumeDiffTheme(h.EditorTheme, st.palette)
				ds.Font = editor.Font{Family: "monospace", Size: st.fontSize}
				ds.LineHeight = st.lineHeight
			}
			readStyle := func(pal theme.Palette) plumeDiffStyleKey {
				return plumeDiffStyleKey{
					palette:    pal,
					split:      splitFn(),
					wrap:       wrapFn(),
					fontSize:   clampDiffFloat(fontSizeFn(), minPlumeDiffFont, maxPlumeDiffFont, defaultPlumeDiffFont),
					lineHeight: clampDiffFloat(lineHeightFn(), minPlumeDiffLineH, maxPlumeDiffLineH, defaultPlumeDiffLineH),
				}
			}
			applyStyle(ui.Untrack(func() plumeDiffStyleKey { return readStyle(r.Peek()) }))

			layoutRev := ui.NewSignal(uint64(0))
			mountedLayout := ds.Layout
			firstSync := true
			ui.Watch(func() plumeDiffStyleKey {
				return readStyle(r.Get())
			}, func(cur, _ plumeDiffStyleKey) {
				if firstSync {
					firstSync = false
					return
				}
				applyStyle(cur)
				if ds.Layout != mountedLayout {
					mountedLayout = ds.Layout
					layoutRev.Set(layoutRev.Peek() + 1)
					return
				}
				ds.Refresh()
			})

			renderView := func(fillHeight bool) {
				ui.DynamicOn(func() plumeDiffMountKey {
					return plumeDiffMountKey{
						locale: locales.ActiveLocale(),
						rev:    layoutRev.Get(),
					}
				}, func(plumeDiffMountKey) {
					attrs := []s.Attr{s.Width(s.Fill)}
					if fillHeight {
						attrs = append(attrs, s.Height(s.Fill))
					}
					editor.DiffView(ds).Style(attrs...)
				})
			}

			if ds.FitContent {
				ui.Box().Key(baseKey + "-fit").Style(s.Width(s.Fill)).Children(func() {
					renderView(false)
				})
				return
			}
			hPx := ui.Untrack(func() float32 {
				return clampDiffFloat(maxHeightFn(), minPlumeDiffHeight, maxPlumeDiffHeight, defaultPlumeDiffHeight)
			})
			scrollBox := ui.Box().Key(baseKey+"-box").Style(
				s.Width(s.Fill), s.Height(hPx), s.Overflow(s.Clip),
			)
			// 因为 DiffView 滚动分发落在 Pass 2，所以挂防穿透锁避免滑到底时立刻穿透外层列表。
			kit.GuardNestedEditorScroll(scrollBox, ds.ScrollY)
			scrollBox.Children(func() {
				renderView(true)
			})
		})
	})
}

func buildPlumeDiffState(ck plumeDiffContentKey) *editor.DiffState {
	totalBytes := len(ck.patch) + len(ck.oldText) + len(ck.newText)
	if totalBytes == 0 || totalBytes > maxPlumeDiffBytes {
		return nil
	}
	oldText, newText := ck.oldText, ck.newText
	if oldText == "" && newText == "" && ck.patch != "" {
		oldText, newText = diffstream.ParseUnifiedPatch(ck.patch)
	}
	ds := diffstream.BuildEditorDiffState(ck.path, oldText, newText)
	if ds == nil {
		return nil
	}
	// 隔离 MyGo DefaultSeparator 等布局期读取 c.Locale()，防止语言切换触发整窗重建。
	ds.RenderSeparator = func(el ui.Element, sep *editor.DiffSeparator) {
		ui.Untrack(func() struct{} {
			editor.DefaultSeparator(el, sep)
			return struct{}{}
		})
	}
	ds.RenderGutterButton = func(el ui.Element, rng editor.DiffLineRange) {
		ui.Untrack(func() struct{} {
			editor.DefaultGutterButton(el, rng)
			return struct{}{}
		})
	}
	ds.RenderHunkActions = func(el ui.Element, act *editor.DiffHunkActions) {
		ui.Untrack(func() struct{} {
			editor.DefaultHunkActions(el, act)
			return struct{}{}
		})
	}
	return ds
}

func resolvePlumeDiffTheme(custom func(theme.Palette) *editor.Theme, cur theme.Palette) *editor.Theme {
	if custom != nil {
		if th := custom(cur); th != nil {
			return th
		}
	}
	ct := codetheme.SyntaxColors(cur, cur.CodeBg, "", "")
	fg := ct.Text
	ct.LineNumber = fg.Alpha(0.45)
	ct.ActiveLineNumber = fg
	ct.ActiveLine = fg.Alpha(0.04)
	ct.Selection = cur.Accent.Alpha(0.24)
	ct.InactiveSelection = fg.Alpha(0.10)
	ct.Cursor = fg
	ct.IndentGuide = fg.Alpha(0.10)
	ct.ActiveIndentGuide = fg.Alpha(0.22)
	if ct.Added.A == 0 {
		ct.Added = cur.Ok
	}
	if ct.Deleted.A == 0 {
		ct.Deleted = cur.Danger
	}
	ct.Modified = cur.Accent
	return ct
}

func clampDiffFloat(raw float64, lo, hi, fallback float32) float32 {
	if raw <= 0 {
		return fallback
	}
	v := float32(raw)
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
