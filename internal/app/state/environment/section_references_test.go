package environment

import (
	"fmt"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestReferencesEmptyHiddenButInMenuCatalog(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-ref-empty",
			CWD:       "/work/plume",
			Reduced:   true,
			Prefs:     func() Prefs { return Prefs{Open: true} },
		},
	}

	var sections []SectionSnapshot
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		sections = BuildSections(m, st, host)
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 800, sections)
		})
	}, 800, 560)
	tester.Frame()

	var refSnap SectionSnapshot
	for _, s := range sections {
		if s.ID == SectionReferences {
			refSnap = s
			break
		}
	}
	if refSnap.ID != SectionReferences || refSnap.Place != PlaceOutput || refSnap.Order != 90 || !refSnap.ShowCount {
		t.Fatalf("空引用分节应保留完整元数据: %+v", refSnap)
	}
	if refSnap.HasContent || refSnap.ItemCount != 0 {
		t.Fatalf("无引用时应隐藏内容且计数为 0: %+v", refSnap)
	}
	if tester.HasText(m.EnvSectionReferences()) {
		t.Fatalf("无引用时卡片不应渲染「引用」分组，实际=%q", tester.Texts())
	}

	catalog := MenuCatalog(sections)
	if len(catalog) != 4 || catalog[3].ID != SectionReferences || catalog[3].Label != m.EnvSectionReferences() {
		t.Fatalf("右键菜单目录应包含 4 项且末项为 references: %+v", catalog)
	}
}

func TestDedupeReferencesPreservesOrderAndDropsEmpty(t *testing.T) {
	bmp1 := makeTestBitmap(color.RGBA{R: 20, G: 100, B: 220, A: 255})
	bmp2 := makeTestBitmap(color.RGBA{R: 220, G: 80, B: 40, A: 255})

	resolve1 := func() *ui.Bitmap { return bmp1 }
	files, images := DedupeReferences(
		[]ReferenceFile{
			{Name: "", Path: ""},
			{Name: "a.go", Path: "/repo/a.go"},
			{Name: "dup.go", Path: "/repo/a.go"},
			{Name: "", Path: "/repo/sub/b.md"},
		},
		[]ReferenceImage{
			{Key: "", Bitmap: bmp1},
			{Key: "img-1.png", Bitmap: bmp1, ResolveBitmap: resolve1},
			{Key: "img-1.png", Bitmap: bmp2},
			{Key: "img-2.png", Bitmap: bmp2},
		},
	)

	if len(files) != 2 || files[0].Name != "a.go" || files[0].Path != "/repo/a.go" ||
		files[1].Name != "b.md" || files[1].Path != "/repo/sub/b.md" {
		t.Fatalf("文件去重结果异常: %+v", files)
	}
	if len(images) != 2 || images[0].Key != "img-1.png" || images[0].Bitmap != bmp1 || images[0].ResolveBitmap == nil ||
		images[1].Key != "img-2.png" || images[1].Bitmap != bmp2 {
		t.Fatalf("图片去重结果异常: %+v", images)
	}
}

func TestReferencesPaginationExpandClicksAndCollapse(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	bmp := makeTestBitmap(color.RGBA{R: 60, G: 140, B: 240, A: 255})

	files := make([]ReferenceFile, 0, 12)
	for i := 1; i <= 10; i++ {
		files = append(files, ReferenceFile{
			Name: fmt.Sprintf("doc-%02d.txt", i),
			Path: fmt.Sprintf("/work/plume/doc-%02d.txt", i),
		})
	}
	// 追加 2 个重复文件校验去重计数。
	files = append(files,
		ReferenceFile{Name: "doc-01.txt", Path: "/work/plume/doc-01.txt"},
		ReferenceFile{Name: "doc-02.txt", Path: "/work/plume/doc-02.txt"},
	)

	images := make([]ReferenceImage, 0, 11)
	for i := 1; i <= 10; i++ {
		var imgBmp *ui.Bitmap
		if i%2 == 1 {
			imgBmp = bmp
		}
		images = append(images, ReferenceImage{
			Key:    fmt.Sprintf("shot-%02d.png", i),
			Bitmap: imgBmp,
		})
	}
	images = append(images, ReferenceImage{Key: "shot-01.png", Bitmap: bmp})

	var openedFile string
	openedImageIdx := -1
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-ref-full",
			CWD:       "/work/plume",
			Reduced:   true,
			Prefs:     prefsSig.Get,
			OnSavePrefs: func(next Prefs) {
				prefsSig.Set(next)
			},
		},
		ReferenceHost: ReferenceHost{
			RefFiles:  files,
			RefImages: images,
			OnOpenFile: func(path string) {
				openedFile = path
			},
			OnOpenImage: func(index int) {
				openedImageIdx = index
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		sections := BuildSections(m, st, host)
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 800, sections)
		})
	}, 800, 720)
	tester.Frame()

	// 头部展示「引用」与去重总数 20，默认展示前 8 文件 + 前 8 图片 + 「还有 4 项」。
	if !tester.HasText(m.EnvSectionReferences()) || !tester.HasText("20") {
		t.Fatalf("引用分节标题应显示总数 20，实际=%q", tester.Texts())
	}
	if !tester.HasText("doc-01.txt") || !tester.HasText("doc-08.txt") {
		t.Fatalf("默认应展示前 8 个文件芯片，实际=%q", tester.Texts())
	}
	if tester.HasText("doc-09.txt") || tester.HasText("doc-10.txt") {
		t.Fatalf("默认不应展示第 9/10 个文件芯片，实际=%q", tester.Texts())
	}
	if _, ok := tester.Find(m.EnvSectionReferences() + " 8"); !ok {
		t.Fatalf("默认应渲染第 8 张图片缩略图")
	}
	if _, ok := tester.Find(m.EnvSectionReferences() + " 9"); ok {
		t.Fatalf("默认不应渲染第 9 张图片缩略图")
	}
	moreLabel := m.EnvMoreItems(4)
	if !tester.HasText(moreLabel) {
		t.Fatalf("应展示展开按钮 %q，实际=%q", moreLabel, tester.Texts())
	}

	// 点击第 3 张缩略图回调 index == 2；点击文件芯片回调完整路径。
	if err := tester.Click(m.EnvSectionReferences() + " 3"); err != nil {
		t.Fatalf("点击第 3 张缩略图失败: %v", err)
	}
	if openedImageIdx != 2 {
		t.Fatalf("点击第 3 张缩略图应回调 index=2，实际=%d", openedImageIdx)
	}
	if err := tester.Click("doc-02.txt"); err != nil {
		t.Fatalf("点击文件芯片 doc-02.txt 失败: %v", err)
	}
	if openedFile != "/work/plume/doc-02.txt" {
		t.Fatalf("点击文件芯片路径回调异常: got=%q", openedFile)
	}

	// 点击「还有 4 项」后展示全部 10 文件与 10 图片，展开按钮消失。
	if err := tester.Click(moreLabel); err != nil {
		t.Fatalf("点击展开更多按钮失败: %v", err)
	}
	tester.Frame()
	if !st.AllReferences {
		t.Fatalf("点击后 AllReferences 应置为 true")
	}
	if !tester.HasText("doc-09.txt") || !tester.HasText("doc-10.txt") {
		t.Fatalf("展开后应展示全部 10 个文件，实际=%q", tester.Texts())
	}
	if _, ok := tester.Find(m.EnvSectionReferences() + " 10"); !ok {
		t.Fatalf("展开后应展示第 10 张图片缩略图")
	}
	if tester.HasText(moreLabel) {
		t.Fatalf("展开后不应继续显示 %q", moreLabel)
	}

	// 点击「引用」分组头折叠：隐藏芯片但保留计数 20。
	if err := tester.Click(m.EnvSectionReferences()); err != nil {
		t.Fatalf("点击折叠引用分节失败: %v", err)
	}
	tester.Frame()
	if !prefsSig.Peek().IsCollapsed(SectionReferences) {
		t.Fatalf("点击标题应将 references 加入 Collapsed: %+v", prefsSig.Peek())
	}
	if tester.HasText("doc-01.txt") {
		t.Fatalf("折叠后不应继续渲染文件芯片")
	}
	if !tester.HasText("20") {
		t.Fatalf("折叠后分组头仍应保留计数 20，实际=%q", tester.Texts())
	}
}

func TestReferencesReactiveThumbUpdatesFromPlaceholderToBitmap(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	countGreen := func(tester *ui.Tester, rect ui.Rect) int {
		im := tester.Image()
		n := 0
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				px := im.RGBAAt(x, y)
				if int(px.G) > int(px.R)+40 && int(px.G) > int(px.B)+40 {
					n++
				}
			}
		}
		return n
	}

	greenBmp := makeTestBitmap(color.RGBA{R: 30, G: 225, B: 60, A: 255})
	for _, tc := range []struct {
		name      string
		imgName   string
		minPixels int
	}{
		{name: "named-row", imgName: "剪贴板图片.png", minPixels: 120},
		{name: "unnamed-grid", imgName: "", minPixels: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			bmpSig := ui.NewSignal[*ui.Bitmap](nil)
			host := Host{
				ContextHost: ContextHost{
					SessionID: "sess-ref-async-" + tc.name,
					CWD:       "/work/plume",
					Reduced:   true,
					Prefs:     func() Prefs { return Prefs{Open: true} },
				},
				ReferenceHost: ReferenceHost{
					RefImages: []ReferenceImage{{
						Key:           "clip.png",
						Name:          tc.imgName,
						ResolveBitmap: bmpSig.Get,
					}},
				},
			}

			tester := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(p.Shell))
				sections := BuildSections(m, st, host)
				ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					BuildCard(m, st, host, 800, sections)
				})
			}, 800, 560)
			tester.Frame()

			rect, ok := tester.Find(m.EnvSectionReferences() + " 1")
			if !ok {
				t.Fatalf("未找到引用图片项")
			}
			if before := countGreen(tester, rect); before != 0 {
				t.Fatalf("位图未就绪前应显示占位图标，实际绿色像素=%d", before)
			}

			bmpSig.Set(greenBmp)
			tester.Frame()
			if after := countGreen(tester, rect); after < tc.minPixels {
				t.Fatalf("位图就绪后应局部刷新为缩略图（>= %d 像素），实际=%d", tc.minPixels, after)
			}
		})
	}
}

func BenchmarkCollectSessionReferences(b *testing.B) {
	type syntheticMsg struct {
		mine       bool
		files      []ReferenceFile
		images     []ReferenceImage
		toolImages []ReferenceImage
	}
	// 50 条消息规模：合计 20 份唯一文件 + 20 张唯一图片，穿插重复引用与空项。
	msgs := make([]syntheticMsg, 50)
	for i := range msgs {
		if i%2 == 0 {
			idx := (i / 2) % 20
			msgs[i] = syntheticMsg{
				mine: true,
				files: []ReferenceFile{
					{Name: fmt.Sprintf("file-%02d.go", idx), Path: fmt.Sprintf("/repo/pkg/file-%02d.go", idx)},
					{Name: "dup.go", Path: "/repo/pkg/file-00.go"},
					{Name: "", Path: ""},
				},
				images: []ReferenceImage{
					{Key: fmt.Sprintf("user-img-%02d.png", idx%10)},
					{Key: "user-img-00.png"},
				},
			}
		} else {
			idx := (i / 2) % 10
			msgs[i] = syntheticMsg{
				mine: false,
				toolImages: []ReferenceImage{
					{Key: fmt.Sprintf("tool-img-%02d.png", idx)},
					{Key: "tool-img-00.png"},
				},
			}
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rawFiles := make([]ReferenceFile, 0, 32)
		rawImages := make([]ReferenceImage, 0, 32)
		for _, msg := range msgs {
			if msg.mine {
				rawFiles = append(rawFiles, msg.files...)
				rawImages = append(rawImages, msg.images...)
			} else {
				rawImages = append(rawImages, msg.toolImages...)
			}
		}
		files, images := DedupeReferences(rawFiles, rawImages)
		if len(files) != 20 || len(images) != 20 {
			b.Fatalf("unexpected dedupe counts: files=%d images=%d", len(files), len(images))
		}
	}
}
