package transcript

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	"plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	uimd "plume/internal/ui/engines/markdown"
)

// 插件（拍档群聊）正文经 BuildSessionMarkdown 渲染时，媒体与预览要和主对话回复一样能用：
// 文件链接点开预览、视频链接点开预览（预览面板负责播放）、图片点开看大图、代码块带复制按钮与语法着色。

type mediaPreview struct {
	path string
	line int
}

type mediaLightbox struct {
	cwd   string
	msgID int
	url   string
	title string
}

// mediaPage 记一次「按整段正文收图」打开的大图：root 是解析相对路径的目录，doc 是交过去的整段正文。
type mediaPage struct {
	root  string
	doc   string
	url   string
	title string
}

type mediaEnv struct {
	app        *state.App
	host       *Host
	dir        string
	sid        string
	previews   []mediaPreview
	lightboxes []mediaLightbox
	pages      []mediaPage
}

func newMediaEnv(t *testing.T) *mediaEnv {
	t.Helper()
	env := &mediaEnv{dir: t.TempDir(), sid: "gs-media"}
	for name, body := range map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"demo.mp4": "\x00\x00\x00\x18ftypmp42",
		"shot.png": "\x89PNG\r\n\x1a\n",
	} {
		if err := os.WriteFile(filepath.Join(env.dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env.app = &state.App{
		CurrentID: "other",
		Sessions:  []session.Summary{{ID: env.sid, CWD: env.dir}},
		Views:     map[string]*state.SessionView{env.sid: {Id: env.sid}},
	}
	env.host = &Host{Deps: Deps{Markdown: &chatmd.Host{Deps: chatmd.Deps{
		OpenFilePreviewAtLine: func(path string, line int) {
			env.previews = append(env.previews, mediaPreview{path: path, line: line})
		},
		OpenMarkdownImageLightbox: func(_, _, cwd string, msgID int, url, title string) {
			env.lightboxes = append(env.lightboxes, mediaLightbox{cwd: cwd, msgID: msgID, url: url, title: title})
		},
		OpenDocumentMarkdownImageLightbox: func(root, doc, url, title string) {
			env.pages = append(env.pages, mediaPage{root: root, doc: doc, url: url, title: title})
		},
	},
	}},
	}
	for _, name := range []string{"main.go", "demo.mp4"} {
		env.waitIndexed(t, name)
	}
	return env
}

func (env *mediaEnv) waitIndexed(t *testing.T, file string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !filelink.ResolveWorkspaceFileRefFor(env.app, env.host.Markdown.FileLink, env.dir, env.sid, file, nil).Ok {
		if time.Now().After(deadline) {
			t.Fatalf("等不到工作区索引出现 %s", file)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (env *mediaEnv) render(text string, width, height int) *ui.Tester {
	tt := ui.NewTester(func() {
		ui.Column().Style().Children(func() {
			BuildSessionMarkdown(env.app, env.host, "media-md", env.sid, env.dir, text, nil, nil, nil, false)
		})
	}, float32(width), float32(height))
	tt.Frame()
	tt.Frame()
	return tt
}

func TestSessionMarkdownFileLinkOpensPreview(t *testing.T) {
	env := newMediaEnv(t)
	tt := env.render("`main.go:3`", 640, 200)
	clickLinkText(t, tt, "main.go:3")
	want := mediaPreview{path: filepath.Join(env.dir, "main.go"), line: 3}
	if len(env.previews) != 1 || env.previews[0] != want {
		t.Fatalf("点文件链接应打开预览并定位到第 3 行：got=%+v want=%+v", env.previews, want)
	}
}

func TestSessionMarkdownVideoLinkOpensPreview(t *testing.T) {
	env := newMediaEnv(t)
	tt := env.render("[演示录屏](demo.mp4)", 640, 200)
	clickLinkText(t, tt, "演示录屏")
	if len(env.previews) != 1 || env.previews[0].path != filepath.Join(env.dir, "demo.mp4") {
		t.Fatalf("点视频链接应交给预览面板（与主对话相同，预览里播放）：got=%+v", env.previews)
	}
}

// 点开回复里的一张图，要把整段回复交给看大图：按成员会话的工作目录收齐这条回复里的全部图，像主对话那样能左右翻。
func TestSessionMarkdownImageOpensLightbox(t *testing.T) {
	env := newMediaEnv(t)
	const reply = "![现场截图](shot.png)\n\n![第二张](two.png)"
	var opts *uimd.Options
	tt := ui.NewTester(func() {
		opts = SessionMarkdownOptions(env.app, env.host, env.sid, env.dir, false, func() string { return reply })
		uimd.View(reply, opts).Key("media-md")
	}, 640, 240)
	tt.Frame()
	if opts == nil || opts.OpenImage == nil || opts.LoadImage == nil {
		t.Fatal("群聊正文的 Markdown 选项没挂上主对话的图片加载与看大图")
	}
	opts.OpenImage(uimd.ImageInfo{URL: "two.png", Alt: "第二张"})
	want := mediaPage{root: env.dir, doc: reply, url: "two.png", title: "第二张"}
	if len(env.pages) != 1 || env.pages[0] != want || len(env.lightboxes) != 0 {
		t.Fatalf("点图片应按整段回复打开大图：pages=%+v lightboxes=%+v want=%+v", env.pages, env.lightboxes, want)
	}
	tt.Close()
}

func TestSessionMarkdownCodeBlockHasCopyAndHighlight(t *testing.T) {
	env := newMediaEnv(t)
	tt := env.render("```go\nfunc main() {\n\treturn \"partners\"\n}\n```", 640, 200)
	if !tt.HasText(locales.MdCopyCode()) {
		t.Fatalf("群聊代码块缺主对话的复制按钮，texts=%q", tt.Texts())
	}
	if n := saturatedPixels(tt.Image()); n == 0 {
		t.Fatal("群聊 Go 代码块没有语法着色（画面里找不到彩色字）")
	}
	plain := env.render("```\nfunc main() {\n\treturn \"partners\"\n}\n```", 640, 200)
	if n := saturatedPixels(plain.Image()); n != 0 {
		t.Fatalf("对照组：不标语言的代码块不应着色，却有 %d 个彩色像素，彩色检测不可靠", n)
	}
}

func TestSentAttachmentsLikeMainBubble(t *testing.T) {
	env := newMediaEnv(t)
	var opened []string
	env.host.Composer = &composer.Host{
		MediaHost: composer.MediaHost{
			OpenFilePreview: func(path string) { opened = append(opened, path) },
		},
	}
	shot := filepath.Join(env.dir, "shot.png")
	demo := filepath.Join(env.dir, "demo.mp4")
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			BuildSentAttachments(env.app, env.host, "att", "", []string{shot, demo})
		})
	}, 640, 240)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if err := tt.Click(locales.ChatViewImageLabel("shot.png")); err != nil {
		t.Fatalf("图片附件应是主对话那样能点开的缩略图：%v，texts=%q", err, tt.Texts())
	}
	tt.Frame()
	box := env.app.MainWindow().Lightbox.PeekActive()
	if box == nil || len(box.Images) != 1 || box.Images[0].Path != shot {
		t.Fatalf("点缩略图应打开这张图的大图：%+v", box)
	}
	clickLinkText(t, tt, "demo.mp4")
	if len(opened) != 1 || opened[0] != demo {
		t.Fatalf("点视频附件芯片应与主对话一样进预览播放：%v", opened)
	}
}

// clickLinkText 点正文里唯一的链接：链接是文字里的行内片段、不是单独的元素，所以按位置点在正文开头。
func clickLinkText(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for _, text := range tt.Texts() {
		if !strings.Contains(text, label) {
			continue
		}
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("找不到正文 %q 的位置", text)
		}
		tt.ClickAt(ui.Point{X: r.X + 24, Y: r.Y + r.H/2})
		tt.Frame()
		return
	}
	t.Fatalf("正文里没有链接 %q，texts=%q", label, tt.Texts())
}

// saturatedPixels 数出明显带色相的像素：灰阶文字与底色都不算，语法着色的关键字、字符串才算。
func saturatedPixels(img *image.RGBA) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			hi := max(c.R, c.G, c.B)
			lo := min(c.R, c.G, c.B)
			if hi-lo > 70 {
				n++
			}
		}
	}
	return n
}
