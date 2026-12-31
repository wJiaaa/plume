// panel_review_diff_test.go 覆盖交付评审超大 Diff 禁用 FitContent 改定高滚动、多文件默认展开上限、与 PreviewRev 解耦以及后台图片 Diff 解码。
package preview

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

func strPtr(v string) *string { return &v }

func makeTestReviewPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertReviewReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestReviewOversizedDiffDisablesFitContentAndUsesFixedHeightContainer(t *testing.T) {
	a := &state.App{}
	h := bindPreviewTestOpeners(a, &Host{})

	smallOld := "line1\nline2\nline3\n"
	smallNew := "line1\nline2-edited\nline3\nline4\n"

	var bigOldBuilder, bigNewBuilder strings.Builder
	totalLines := diffstream.DefaultDiffFitContentMaxLines + 40
	for i := 0; i < totalLines; i++ {
		fmt.Fprintf(&bigOldBuilder, "old line %d\n", i)
		fmt.Fprintf(&bigNewBuilder, "new line %d\n", i)
	}
	bigOld := bigOldBuilder.String()
	bigNew := bigNewBuilder.String()

	sum := filechanges.Summary{
		Files: []filechanges.ChangedFile{
			{Path: "/ws/small.go", DisplayPath: "small.go", Before: &smallOld, After: &smallNew, Added: 2, Removed: 1},
			{Path: "/ws/large.go", DisplayPath: "large.go", Before: &bigOld, After: &bigNew, Added: totalLines, Removed: totalLines},
		},
	}

	OpenReviewPanel(a, h, "s1", "/ws", "turn-1", "变更审核", "", sum)
	ids := h.sortedReviewIDs()
	if len(ids) != 1 {
		t.Fatalf("应打开 1 个审核标签，got=%d", len(ids))
	}
	tabID := ids[0]
	st := h.reviewState(tabID)
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelReview), Owner: st.Owner}

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	tt := ui.NewTesterWith(func() {
		palSig := ui.NewSignal(p)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildReviewPane(a, h, ref)
	}, 720, 640, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	smallDS := st.activeDiff("/ws/small.go")
	largeDS := st.activeDiff("/ws/large.go")
	if smallDS == nil || largeDS == nil {
		t.Fatalf("小文件与大文件均应挂载 DiffState：small=%v large=%v", smallDS != nil, largeDS != nil)
	}
	if !smallDS.FitContent {
		t.Fatal("未超限小文件 Diff 应保持 FitContent=true")
	}
	if largeDS.FitContent {
		t.Fatalf("超过 %d 行的大文件 Diff 必须禁用 FitContent", diffstream.DefaultDiffFitContentMaxLines)
	}
	// 单侧行数未超限但预统计增删总行数超限时，同样应直接禁用 FitContent 而无需构造 DiffState。
	halfLines := diffstream.DefaultDiffFitContentMaxLines/2 + 20
	halfDoc := statewf.NewDiffDocument("half.go", strings.Repeat("a\n", halfLines), strings.Repeat("b\n", halfLines))
	if reviewDiffFitsContent(halfDoc, filechanges.ChangedFile{Added: halfLines, Removed: halfLines}) {
		t.Fatalf("增删合计 %d 行超过 %d 上限时应禁用 FitContent", halfLines*2, diffstream.DefaultDiffFitContentMaxLines)
	}
	assertReviewReactiveClean(t, tt)
}

func TestReviewDefaultExpandedFilesAndDecoupledPreviewRefresh(t *testing.T) {
	a := &state.App{}
	h := bindPreviewTestOpeners(a, &Host{})

	files := make([]filechanges.ChangedFile, 0, 6)
	for i := 0; i < 6; i++ {
		path := fmt.Sprintf("/ws/f%d.go", i)
		files = append(files, filechanges.ChangedFile{
			Path:        path,
			DisplayPath: fmt.Sprintf("f%d.go", i),
			Before:      strPtr("old\n"),
			After:       strPtr("new\n"),
			Added:       1,
			Removed:     1,
		})
	}
	OpenReviewPanel(a, h, "s1", "/ws", "turn-2", "整轮审核", "", filechanges.Summary{Files: files})
	ids := h.sortedReviewIDs()
	tabID := ids[0]
	st := h.reviewState(tabID)
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelReview), Owner: st.Owner}

	// 多文件整轮审核默认最多展开 defaultReviewMaxExpandedFiles 个文件。
	expanded := 0
	for i, f := range files {
		if st.OpenFiles[f.Path] {
			expanded++
			if i >= defaultReviewMaxExpandedFiles {
				t.Fatalf("第 %d 个文件不应默认展开", i)
			}
		} else if i < defaultReviewMaxExpandedFiles {
			t.Fatalf("前 %d 个文件应默认展开，缺失 idx=%d", defaultReviewMaxExpandedFiles, i)
		}
	}
	if expanded != defaultReviewMaxExpandedFiles {
		t.Fatalf("默认展开文件数应为 %d，got=%d", defaultReviewMaxExpandedFiles, expanded)
	}

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	tt := ui.NewTesterWith(func() {
		palSig := ui.NewSignal(p)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildReviewPane(a, h, ref)
	}, 720, 640, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	firstDS := st.activeDiff(files[0].Path)
	if firstDS == nil {
		t.Fatal("首文件应已挂载 DiffState")
	}
	if st.activeDiff(files[4].Path) != nil {
		t.Fatal("默认折叠的第 5 个文件不应预先构建 DiffState")
	}

	// 普通文件预览 PreviewRev 波动不得触发审核 DiffState 重建。
	a.PanelSignals().BumpPreview()
	a.PanelSignals().BumpPreview()
	tt.Frame()
	if st.activeDiff(files[0].Path) != firstDS {
		t.Fatal("无关 PreviewRev 波动不得重建审核面板 DiffState")
	}
	assertReviewReactiveClean(t, tt)
}

func TestReviewAsyncImageDiffDecodeDisplaysLoadingThenImage(t *testing.T) {
	uiQueue := make(chan func(), 16)
	a := &state.App{RT: &state.Runtime{}}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	h := bindPreviewTestOpeners(a, &Host{})

	oldPNG := makeTestReviewPNG(t, color.RGBA{R: 220, G: 40, B: 40, A: 255})
	newPNG := makeTestReviewPNG(t, color.RGBA{R: 40, G: 180, B: 60, A: 255})
	imgPath := "/ws/logo.png"
	sum := filechanges.Summary{
		Files: []filechanges.ChangedFile{
			{
				Path:        imgPath,
				DisplayPath: "logo.png",
				IsImage:     true,
				BeforeBytes: oldPNG,
				AfterBytes:  newPNG,
			},
		},
	}

	OpenReviewPanel(a, h, "s1", "/ws", "turn-img", "图片审核", "", sum)
	tabID := h.sortedReviewIDs()[0]
	st := h.reviewState(tabID)
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelReview), Owner: st.Owner}

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	tt := ui.NewTesterWith(func() {
		palSig := ui.NewSignal(p)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildReviewPane(a, h, ref)
	}, 720, 520, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	// 后台队列未排空前不应在主线程同步解码，应先展示加载占位。
	if st.ImageDiffs[imgPath] != nil {
		t.Fatal("有 Dispatch 时图片 Diff 应走后台解码，主线程首帧不应同步填满 ImageDiffs")
	}
	if _, ok := tt.Find(locales.GitDiffLoading()); !ok {
		t.Fatalf("图片 Diff 后台解码期间应展示加载占位，texts=%v", tt.Texts())
	}

	drainPreviewQueueUntil(t, uiQueue, func() bool { return st.ImageDiffs[imgPath] != nil })
	tt.Frame()

	got := st.ImageDiffs[imgPath]
	if got == nil || got.OldBmp == nil || got.NewBmp == nil || got.OldW != 4 || got.OldH != 3 || got.NewW != 4 || got.NewH != 3 {
		t.Fatalf("后台解码完成后应写入有效前后位图尺寸 4x3：got=%+v", got)
	}
	assertReviewReactiveClean(t, tt)
}
