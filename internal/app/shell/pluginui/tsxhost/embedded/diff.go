// diff.go 实现外部 TSX 插件通用的原生代码差异视图 <PlumeDiff>，
// 只读补丁经 MyGo 原生 editor.ParsePatch + DiffState.SetPatch 解析，并统一复用 kit.DiffView、kit.RefreshDiffState 与嵌套滚动防穿透锁。
package embedded

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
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

var (
	errMalformedUnifiedPatch = errors.New("invalid unified patch: malformed hunk header")
	errEmptyUnifiedPatch     = errors.New("invalid unified patch: no valid hunks found")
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
			ds, parseErr := buildPlumeDiffState(ck)
			if parseErr != nil {
				renderPlumeDiffError(baseKey, parseErr)
				return
			}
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

			firstSync := true
			ui.Watch(func() plumeDiffStyleKey {
				return readStyle(r.Get())
			}, func(cur, _ plumeDiffStyleKey) {
				if firstSync {
					firstSync = false
					return
				}
				applyStyle(cur)
				kit.RefreshDiffState(ds)
			})

			if ds.FitContent {
				kit.DiffView(ds).Key(baseKey + "-fit").Style(s.Width(s.Fill))
				return
			}
			scrollBox := ui.Box().Key(baseKey+"-box").Style(
				s.Width(s.Fill),
				s.Height(func() float32 {
					return clampDiffFloat(maxHeightFn(), minPlumeDiffHeight, maxPlumeDiffHeight, defaultPlumeDiffHeight)
				}),
				s.Overflow(s.Clip),
			)
			// 因为 DiffView 滚动分发落在 Pass 2，所以挂防穿透锁避免滑到底时立刻穿透外层列表。
			kit.GuardNestedEditorScroll(scrollBox, ds.ScrollY)
			scrollBox.Children(func() {
				kit.DiffView(ds).Key(baseKey+"-dv").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
	})
}

func renderPlumeDiffError(baseKey string, parseErr error) {
	detail := parseErr.Error()
	feedback.Banner(feedback.BannerSpec{
		Key:    baseKey + "-err",
		Tone:   feedback.BannerDanger,
		Icon:   icons.CircleAlert,
		Title:  locales.ExtMarketStatusLoadFailed,
		Detail: func() string { return detail },
	})
}

func buildPlumeDiffState(ck plumeDiffContentKey) (*editor.DiffState, error) {
	totalBytes := len(ck.patch) + len(ck.oldText) + len(ck.newText)
	if totalBytes == 0 || totalBytes > maxPlumeDiffBytes {
		return nil, nil
	}
	if ck.oldText != "" || ck.newText != "" {
		return diffstream.BuildEditorDiffState(ck.path, ck.oldText, ck.newText), nil
	}
	return buildPatchDiffState(ck.path, ck.patch)
}

func buildPatchDiffState(filePath, patch string) (*editor.DiffState, error) {
	if strings.TrimSpace(patch) == "" {
		return nil, nil
	}
	files, err := editor.ParsePatch(patch)
	if err != nil {
		return nil, fmt.Errorf("invalid unified patch: %w", err)
	}
	if len(files) == 0 {
		if hasMalformedHunkMarker(patch) {
			return nil, errMalformedUnifiedPatch
		}
		return nil, errEmptyUnifiedPatch
	}
	fp, ok := selectPatchFile(files, filePath)
	if !ok {
		if hasMalformedHunkMarker(patch) {
			return nil, errMalformedUnifiedPatch
		}
		if allMetadataOnlyPatches(files) {
			return nil, nil
		}
		return nil, errEmptyUnifiedPatch
	}
	if fp.NewName == "" && fp.OldName == "" && filePath != "" {
		fp.NewName = filePath
	}
	ds := &editor.DiffState{
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
	}
	ds.SetPatch(fp)
	if ds.New.Language() == nil && filePath != "" {
		if lang := editor.LanguageFor(filePath); lang != nil {
			ds.Old.SetLanguage(lang)
			ds.New.SetLanguage(lang)
		}
	}
	// 因为 buildPatchDiffState 运行在 ui.DynamicOn 构建期内，所以用 ui.Untrack 隔离 ds.Stats() 的内部信号读取。
	ds.FitContent = ui.Untrack(func() bool {
		added, deleted := ds.Stats()
		if added+deleted > diffstream.DefaultDiffFitContentMaxLines {
			return false
		}
		return max(ds.Old.LineCount(), ds.New.LineCount()) <= diffstream.DefaultDiffFitContentMaxLines
	})
	return ds, nil
}

func selectPatchFile(files []editor.FilePatch, filePath string) (editor.FilePatch, bool) {
	want := filepath.ToSlash(strings.TrimSpace(filePath))
	if want != "" {
		for _, f := range files {
			if f.Binary || len(f.Hunks) == 0 {
				continue
			}
			if filepath.ToSlash(f.NewName) == want || filepath.ToSlash(f.OldName) == want {
				return f, true
			}
		}
	}
	for _, f := range files {
		if !f.Binary && len(f.Hunks) > 0 {
			return f, true
		}
	}
	return editor.FilePatch{}, false
}

func allMetadataOnlyPatches(files []editor.FilePatch) bool {
	for _, f := range files {
		if !f.Binary && f.OldMode == "" && f.NewMode == "" && f.OldName == f.NewName {
			return false
		}
	}
	return true
}

func hasMalformedHunkMarker(patch string) bool {
	for _, raw := range strings.Split(patch, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(line, "@@") {
			return true
		}
	}
	return false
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
