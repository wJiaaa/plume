// diff.go 实现外部 TSX 插件通用的原生代码差异视图 <PlumeDiff>，
// 只读补丁经 MyGo 原生 editor.ParsePatch + DiffState.SetPatch 解析，并统一复用 kit.DiffView、kit.RefreshDiffState 与嵌套滚动防穿透锁。
package embedded

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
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
	// 因为 MyGo editor.ParsePatch 仅解析 "@@ " 开头的合法块头并静默跳过无空格等畸形 "@@" 行，
	// 所以须在解析与选文件之前先校验全部第 0 列 "@@" 行（正文行均以 ' '/'+'/'-'/'\\' 开头，不会命中）。
	if hasMalformedHunkHeader(patch) {
		return nil, errMalformedUnifiedPatch
	}
	files, err := editor.ParsePatch(patch)
	if err != nil {
		return nil, fmt.Errorf("invalid unified patch: %w", err)
	}
	if len(files) == 0 {
		return nil, errEmptyUnifiedPatch
	}
	fp, hasDiff, err := selectPatchFile(files, filePath)
	if err != nil {
		return nil, err
	}
	if !hasDiff {
		return nil, nil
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

func selectPatchFile(files []editor.FilePatch, filePath string) (editor.FilePatch, bool, error) {
	want := filepath.ToSlash(strings.TrimSpace(filePath))
	if want != "" {
		var match *editor.FilePatch
		copyCount := 0
		for i := range files {
			f := &files[i]
			newMatch := filepath.ToSlash(f.NewName) == want
			if !newMatch && filepath.ToSlash(f.OldName) != want {
				continue
			}
			match = f
			if newMatch || !f.Copy {
				break
			}
			// 复制保留源文件，只有源文件自身没有变更且复制目标唯一时才能按源名选中。
			copyCount++
			if copyCount > 1 {
				match = nil
			}
		}
		if match != nil {
			if match.Binary || len(match.Hunks) == 0 {
				return editor.FilePatch{}, false, nil
			}
			return *match, true, nil
		}
		// 仅允许无文件头（OldName/NewName 均为空）的单文件裸 hunk 补丁配合外部传入的 path 渲染。
		if len(files) == 1 && files[0].OldName == "" && files[0].NewName == "" {
			if files[0].Binary || len(files[0].Hunks) == 0 {
				return editor.FilePatch{}, false, errEmptyUnifiedPatch
			}
			return files[0], true, nil
		}
		return editor.FilePatch{}, false, fmt.Errorf("invalid unified patch: file %q not found in patch", want)
	}
	for _, f := range files {
		if !f.Binary && len(f.Hunks) > 0 {
			return f, true, nil
		}
	}
	if allMetadataOnlyPatches(files) {
		return editor.FilePatch{}, false, nil
	}
	return editor.FilePatch{}, false, errEmptyUnifiedPatch
}

func allMetadataOnlyPatches(files []editor.FilePatch) bool {
	for _, f := range files {
		if !f.Binary && f.OldMode == "" && f.NewMode == "" && f.OldName == f.NewName {
			return false
		}
	}
	return true
}

func hasMalformedHunkHeader(patch string) bool {
	for _, raw := range strings.Split(patch, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(line, "@@") && !isValidUnifiedHunkHeader(line) {
			return true
		}
	}
	return false
}

// isValidUnifiedHunkHeader 对齐 MyGo ui/editor/patch.go 中 parseHunkHeader 的严格格式约束：
// 必须满足 "@@ -oldStart[,oldLines] +newStart[,newLines] @@[ section]" 且行号/行数非负。
func isValidUnifiedHunkHeader(line string) bool {
	if !strings.HasPrefix(line, "@@ ") {
		return false
	}
	end := strings.Index(line[3:], " @@")
	if end < 0 {
		return false
	}
	ranges := strings.Fields(line[3 : 3+end])
	if len(ranges) != 2 || !strings.HasPrefix(ranges[0], "-") || !strings.HasPrefix(ranges[1], "+") {
		return false
	}
	return isValidHunkRange(ranges[0][1:]) && isValidHunkRange(ranges[1][1:])
}

func isValidHunkRange(raw string) bool {
	start, count, found := strings.Cut(raw, ",")
	nStart, err := strconv.Atoi(start)
	if err != nil || nStart < 0 {
		return false
	}
	if found {
		nCount, cErr := strconv.Atoi(count)
		if cErr != nil || nCount < 0 {
			return false
		}
	}
	return true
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
