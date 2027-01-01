// panel_review_diff.go 承载交付审核面板的单文件 Diff 体渲染、FitContent 行数上限保护、嵌套滚动锁与后台受限图片 Diff 解码队列。
package preview

import (
	"bytes"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// defaultReviewMaxExpandedFiles 限制多文件整轮审核默认展开文件数，防止一次挂载几十个 DiffView 卡死首帧。
	defaultReviewMaxExpandedFiles = 3
	// reviewFixedDiffHeight 超出 FitContent 行数上限时使用的定高滚动容器高度（与 Git Diff 保持一致）。
	reviewFixedDiffHeight float32 = 420
)

// reviewImageDecodeSem 限制审核面板图片 Diff 后台并发解码数（零互斥锁）。
var reviewImageDecodeSem = make(chan struct{}, 2)

func applyDefaultReviewOpenFiles(openFiles map[string]bool, files []filechanges.ChangedFile, singleFile string) {
	if openFiles == nil {
		return
	}
	if singleFile != "" {
		for _, f := range files {
			if f.Path == singleFile || f.DisplayPath == singleFile {
				openFiles[f.Path] = true
			}
		}
		return
	}
	limit := min(defaultReviewMaxExpandedFiles, len(files))
	for i := 0; i < limit; i++ {
		openFiles[files[i].Path] = true
	}
}

// reviewDiffFitsContent 仅依据预统计增删行数与双侧 Buffer 行数判定 FitContent，
// 严禁在 UI 线程调用 ds.Stats() 触发同步全量 Diff 计算。
func reviewDiffFitsContent(doc *statewf.DiffDocument, f filechanges.ChangedFile) bool {
	if f.Added+f.Removed > diffstream.DefaultDiffFitContentMaxLines {
		return false
	}
	if doc == nil {
		return true
	}
	oldLines, newLines := 0, 0
	if doc.Old != nil {
		oldLines = doc.Old.LineCount()
	}
	if doc.New != nil {
		newLines = doc.New.LineCount()
	}
	return max(oldLines, newLines) <= diffstream.DefaultDiffFitContentMaxLines
}

func (a *view) buildReviewDiffBody(tabID int, st *ReviewTabState, f filechanges.ChangedFile, rowKey string, canSplitMemo *ui.Memo[bool]) {
	pal := theme.Reader()
	if f.IsImage {
		a.buildReviewImageDiffBody(st, f, rowKey)
		return
	}
	if st.DiffDocs == nil {
		st.DiffDocs = map[string]*statewf.DiffDocument{}
	}
	doc := st.DiffDocs[f.Path]
	if doc == nil {
		oldText, newText := "", ""
		if f.Before != nil {
			oldText = *f.Before
		}
		if f.After != nil {
			newText = *f.After
		}
		doc = statewf.NewDiffDocument(f.Path, oldText, newText)
		st.DiffDocs[f.Path] = doc
	}
	ds := &editor.DiffState{
		Old:          doc.Old,
		New:          doc.New,
		Inline:       editor.DiffInlineWordAlt,
		ContextLines: 3,
	}
	ds.FitContent = reviewDiffFitsContent(doc, f)
	st.attachDiff(f.Path, ds)
	ui.OnCleanup(func() { st.detachDiff(f.Path, ds) })
	applyDS := func(curP theme.Palette, canSplit bool) {
		ds.Layout = editor.DiffUnified
		if canSplit && a.app.Prefs.DiffSplit() && !f.IsNew && !f.IsDeleted {
			ds.Layout = editor.DiffSplit
		}
		ds.Wrap, ds.Indicators = a.app.Prefs.DiffWrapEnabled(), a.app.Prefs.DiffIndicators()
		if a.host.PlumeEditorTheme != nil {
			ds.Theme = a.host.PlumeEditorTheme(curP, curP.Shell)
		}
		ds.Font = editor.Font{Family: a.app.ResolvedCodeFont(), Size: max(float32(11.5), a.app.Prefs.CodeFontSizeValue()-1)}
		ds.LineHeight = a.app.Prefs.CodeLineHeightValue()
	}
	ui.Untrack(func() struct{} {
		applyDS(pal.Peek(), canSplitMemo.Peek())
		return struct{}{}
	})
	firstSync := true
	type reviewDiffKey struct {
		palette    theme.Palette
		darkMix    float32
		animating  bool
		canSplit   bool
		split      bool
		wrap       bool
		indicators editor.DiffIndicators
		font       editor.Font
		lineHeight float32
		codeLight  string
		codeDark   string
	}
	// 仅订阅 Diff 布局、主题与代码字号等真实视觉依赖，彻底与普通预览 PreviewRev 及兄弟文件展开信号解耦。
	ui.Watch(func() reviewDiffKey {
		cur := pal.Get()
		k := reviewDiffKey{
			darkMix:    theme.QuantizedDarkMix(cur.DarkMix),
			animating:  cur.Animating,
			canSplit:   canSplitMemo.Get(),
			split:      a.app.Prefs.DiffSplit(),
			wrap:       a.app.Prefs.DiffWrapEnabled(),
			indicators: a.app.Prefs.DiffIndicators(),
			font:       editor.Font{Family: a.app.ResolvedCodeFont(), Size: max(float32(11.5), a.app.Prefs.CodeFontSizeValue()-1)},
			lineHeight: a.app.Prefs.CodeLineHeightValue(),
			codeLight:  a.app.Prefs.CodeLightThemeID(),
			codeDark:   a.app.Prefs.CodeDarkThemeID(),
		}
		// 换肤过渡动画期间仅按量化 DarkMix 步进同步，避免每帧触发 kit.RefreshDiffState 导致 60fps 全量重排。
		if !cur.Animating {
			k.palette = cur
		}
		return k
	}, func(cur, _ reviewDiffKey) {
		if firstSync {
			firstSync = false
			return
		}
		curP := cur.palette
		if cur.animating {
			curP = pal.Peek()
		}
		applyDS(curP, cur.canSplit)
		kit.RefreshDiffState(ds)
	})
	ui.Column().Key(rowKey+"-body").Style(s.Width(s.Fill), s.Background(func() s.Color {
		curP := pal.Get()
		if a.host.PlumeEditorTheme != nil {
			if th := a.host.PlumeEditorTheme(curP, curP.Shell); th != nil && th.Background.IsSet() {
				return th.Background
			}
		}
		return curP.Shell
	})).Children(func() {
		a.buildReviewUndoWarning(f, rowKey)
		if ds.FitContent {
			kit.DiffView(ds).Key(rowKey + "-diff").Style(s.Width(s.Fill))
		} else {
			box := ui.Box().Key(rowKey+"-diff-box").Style(s.Width(s.Fill), s.Height(reviewFixedDiffHeight), s.Overflow(s.Clip))
			kit.GuardNestedEditorScroll(box, ds.ScrollY)
			box.Children(func() {
				kit.DiffView(ds).Key(rowKey+"-diff").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		}
	})
}

func (a *view) buildReviewUndoWarning(f filechanges.ChangedFile, rowKey string) {
	if f.CanUndo || f.UndoReason == "" {
		return
	}
	pal := theme.Reader()
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(4, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft)) }),
	).Children(func() {
		ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(s.Palette.Warning))
		ui.Text(f.UndoReason).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
		if f.Path != "" && !f.IsDeleted {
			action.Button(action.ButtonSpec{
				Key:     rowKey + "-reveal",
				Label:   locales.SettingsRevealInFinder,
				Tone:    action.ToneGhost,
				Size:    action.SizeSM,
				OnClick: func() { mygo.Shell.ShowItemInFolder(f.Path) },
			})
		}
	})
}

func reviewImageDiffMode(f filechanges.ChangedFile) diffstream.ImageDiffMode {
	if f.IsNew {
		return diffstream.ImageDiffAfterOnly
	}
	if f.IsDeleted {
		return diffstream.ImageDiffBeforeOnly
	}
	return diffstream.ImageDiffSideBySide
}

func (a *view) scheduleReviewImageDiffDecode(st *ReviewTabState, f filechanges.ChangedFile) {
	if st == nil || st.disposed {
		return
	}
	if st.ImageDiffs == nil {
		st.ImageDiffs = map[string]*statewf.ReviewImageDiff{}
	}
	if st.ImageDiffs[f.Path] != nil {
		return
	}
	var dispatch func(func())
	if a.app != nil && a.app.RT != nil {
		dispatch = a.app.RT.DispatchFn()
	}
	oldSz := int64(len(f.BeforeBytes))
	newSz := int64(len(f.AfterBytes))
	if dispatch == nil {
		oldBmp, oldW, oldH := kit.DecodeDiffImageBitmap(f.BeforeBytes)
		newBmp, newW, newH := kit.DecodeDiffImageBitmap(f.AfterBytes)
		st.ImageDiffs[f.Path] = &statewf.ReviewImageDiff{
			OldBmp: oldBmp, OldW: oldW, OldH: oldH, OldSizeBytes: oldSz,
			NewBmp: newBmp, NewW: newW, NewH: newH, NewSizeBytes: newSz,
		}
		return
	}
	if st.imageDecoding == nil {
		st.imageDecoding = map[string]bool{}
	}
	if st.imageDecoding[f.Path] {
		return
	}
	st.imageDecoding[f.Path] = true
	gen := st.imageDecodeGen
	path := f.Path
	beforeBytes := bytes.Clone(f.BeforeBytes)
	afterBytes := bytes.Clone(f.AfterBytes)
	tabCtx := kit.EnsureLifeCtx(&st.lifeCtx, &st.lifeCancel, a.app.RT.LifeContext())
	go func() {
		select {
		case reviewImageDecodeSem <- struct{}{}:
		case <-tabCtx.Done():
			return
		}
		defer func() { <-reviewImageDecodeSem }()
		if tabCtx.Err() != nil {
			return
		}
		oldBmp, oldW, oldH := kit.DecodeDiffImageBitmap(beforeBytes)
		newBmp, newW, newH := kit.DecodeDiffImageBitmap(afterBytes)
		if tabCtx.Err() != nil {
			return
		}
		dispatch(func() {
			delete(st.imageDecoding, path)
			if st.disposed || st.imageDecodeGen != gen {
				return
			}
			if st.ImageDiffs == nil {
				st.ImageDiffs = map[string]*statewf.ReviewImageDiff{}
			}
			st.ImageDiffs[path] = &statewf.ReviewImageDiff{
				OldBmp: oldBmp, OldW: oldW, OldH: oldH, OldSizeBytes: oldSz,
				NewBmp: newBmp, NewW: newW, NewH: newH, NewSizeBytes: newSz,
			}
			st.bumpRev()
		})
	}()
}

func (a *view) buildReviewImageDiffBody(st *ReviewTabState, f filechanges.ChangedFile, rowKey string) {
	pal := theme.Reader()
	a.scheduleReviewImageDiffDecode(st, f)
	mode := reviewImageDiffMode(f)
	ui.Column().Key(rowKey+"-body").Style(
		s.Width(s.Fill),
		s.Background(s.Palette.Background),
	).Children(func() {
		a.buildReviewUndoWarning(f, rowKey)
		imgMemo := ui.NewMemo(func() *statewf.ReviewImageDiff {
			_ = st.watchRev()
			if st.ImageDiffs == nil {
				return nil
			}
			return st.ImageDiffs[f.Path]
		})
		ui.DynamicOn(imgMemo.Get, func(img *statewf.ReviewImageDiff) {
			if img == nil {
				ui.Box().Key(rowKey+"-img-loading").Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.GitDiffLoading).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
				return
			}
			sz := max(img.OldSizeBytes, img.NewSizeBytes)
			fallback := locales.GitDiffBinary
			if sz > 0 {
				szText := kit.FormatByteSize(sz)
				fallback = func() string { return locales.GitDiffBinarySized(szText) }
			}
			diffstream.ImageDiff(diffstream.ImageDiffSpec{
				Key:                rowKey + "-img-diff",
				Mode:               mode,
				OldBmp:             img.OldBmp,
				OldWidth:           img.OldW,
				OldHeight:          img.OldH,
				OldSizeBytes:       img.OldSizeBytes,
				NewBmp:             img.NewBmp,
				NewWidth:           img.NewW,
				NewHeight:          img.NewH,
				NewSizeBytes:       img.NewSizeBytes,
				BeforeLabel:        locales.GitP8ImageBefore,
				AfterLabel:         locales.GitP8ImageAfter,
				EmptyLabel:         locales.GitP8ImageEmpty,
				BinaryFallbackText: fallback,
			})
		})
	})
}
