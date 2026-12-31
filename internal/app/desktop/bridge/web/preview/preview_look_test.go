// preview_look_test.go 验证网页内容跟随深浅色与一屏高度的下发：对话里的网页（含模型写成的文件）会变深、会收进一屏，单独打开的文件保持原样。
package preview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/desktop/bridge/web/preview/pagekit"
)

const whiteDesign = `<html><head></head><body style="background:#fff;color:#222"><svg viewBox="0 0 10 10"></svg><button>下一步</button></body></html>`

// scriptPage 记下交给网页执行的脚本。
type scriptPage struct {
	stubPreviewPage
	mu      sync.Mutex
	scripts []string
}

func (p *scriptPage) EvalContext(ctx context.Context, js string) (any, error) {
	p.mu.Lock()
	p.scripts = append(p.scripts, js)
	p.mu.Unlock()
	return p.stubPreviewPage.EvalContext(ctx, js)
}

func (p *scriptPage) take() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := strings.Join(p.scripts, "\n")
	p.scripts = nil
	return out
}

type lookBench struct {
	host        *PreviewHost
	theme       pagekit.Theme
	chat, panel *scriptPage
	snap        PreviewSnapshot
}

// newLookBench 准备一份网页，分别绑在对话和侧栏里；file 为真时来自磁盘文件。
func newLookBench(t *testing.T, file bool) *lookBench {
	t.Helper()
	b := &lookBench{theme: pagekit.DefaultTheme(), chat: &scriptPage{}, panel: &scriptPage{}}
	b.chat.pg, b.panel.pg = &mygo.Page{}, &mygo.Page{}
	lease := webpage.Lease{PluginID: PreviewPluginID, InstanceGen: 1}
	b.host = NewPreviewHost(HostOptions{
		Registry: panelAwareRegistry{newStubSurfaceRegistry(lease)}, Store: NewPreviewStore(t.TempDir()),
		PageTheme: func() pagekit.Theme { return b.theme },
	})
	req := PreviewCreateRequest{SessionID: "s1", Title: "总线仲裁"}
	if file {
		root := t.TempDir()
		req.Path, req.CWD = filepath.Join(root, "chain.html"), root
		if err := os.WriteFile(req.Path, []byte(whiteDesign), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		req.HTML = whiteDesign
	}
	snap, _, err := b.host.CreateOrUpdate(t.Context(), lease, req)
	if err != nil {
		t.Fatal(err)
	}
	b.snap = snap
	b.host.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snap.ID)
		rt.chat.wv, rt.panel.wv = b.chat, b.panel
		next.cards[snap.ID] = rt
		next.boundPages[b.chat.pg] = boundPreviewPage{binding: webpage.PageBinding{Lease: lease, SurfaceID: "chat"}}
		next.boundPages[b.panel.pg] = boundPreviewPage{binding: webpage.PageBinding{Lease: lease, SurfaceID: "panel"}}
		return true
	})
	return b
}

type panelAwareRegistry struct{ *stubSurfaceRegistry }

func (panelAwareRegistry) IsPanelSurface(_ webpage.Lease, surfaceID string) bool {
	return surfaceID == "panel"
}

func (b *lookBench) goDark() {
	b.theme.Dark, b.theme.Page = true, "#1c1c1c"
}

func (b *lookBench) html(t *testing.T, caller *mygo.Page) string {
	t.Helper()
	raw, err := b.host.opts.Store.ResolveEntryHTML(b.snap)
	if err != nil {
		t.Fatal(err)
	}
	return b.host.PageHTML(b.snap, raw, caller)
}

const darkened = "html:not([data-plume-own-dark])>body{filter:"

func TestPageInChatTurnsDarkWithTheApp(t *testing.T) {
	for name, file := range map[string]bool{"直接给源码": false, "模型先写成文件": true} {
		t.Run(name, func(t *testing.T) {
			b := newLookBench(t, file)
			if got := b.html(t, b.chat.pg); strings.Contains(got, darkened) || !strings.Contains(got, whiteDesign[len("<html><head>"):]) {
				t.Fatalf("浅色下应原样显示：%.300s", got)
			}
			b.goDark()
			b.host.ApplyTheme()
			if js := b.chat.take(); !strings.Contains(js, "invert(1)") || !strings.Contains(js, "#1c1c1c !important") {
				t.Fatalf("已经打开的网页应跟着变深：%q", js)
			}
			if got := b.html(t, b.chat.pg); !strings.Contains(got, darkened) {
				t.Fatalf("深色下新打开的网页应直接是深色：%.400s", got)
			}
			b.theme = pagekit.DefaultTheme()
			b.host.ApplyTheme()
			if js := b.chat.take(); js == "" || strings.Contains(js, "invert(1)") {
				t.Fatalf("切回浅色应恢复原样：%q", js)
			}
		})
	}
}

func TestFileOpenedOnItsOwnKeepsItsColors(t *testing.T) {
	b := newLookBench(t, true)
	b.goDark()
	b.host.ApplyTheme()
	if got := b.html(t, b.panel.pg); strings.Contains(got, darkened) || !strings.Contains(got, "html{background:#ffffff}") {
		t.Fatalf("在侧栏单独打开网页文件时应看到它自己的配色：%.300s", got)
	}
	if js := b.panel.take(); strings.Contains(js, "invert(1)") {
		t.Fatalf("换肤不应改动侧栏里的网页文件：%q", js)
	}
}

func TestPageLearnsHowMuchFitsOnScreen(t *testing.T) {
	b := newLookBench(t, false)
	apply := b.host.SetFitHeight(b.snap.ID, 520)
	if apply == nil {
		t.Fatal("已经打开的网页应有要执行的动作")
	}
	apply(t.Context())
	if js := b.chat.take(); !strings.Contains(js, "__plumeFit(520)") {
		t.Fatalf("应通知已经打开的网页：%q", js)
	}
	if b.host.SetFitHeight(b.snap.ID, 520) != nil {
		t.Fatal("高度没变时不应重复通知")
	}
	if got := b.html(t, b.chat.pg); !strings.Contains(got, "__PLUME_FIT__=520") {
		t.Fatalf("重新打开时应带上高度：%.300s", got)
	}
	if got := b.html(t, b.panel.pg); strings.Contains(got, "__PLUME_FIT__=") {
		t.Fatal("侧栏自己能滚动，不应限制高度")
	}

	// 展示前的检查还没有卡片，用最近一次的高度，量出来的才和展示时一样高。
	check := &mygo.Page{}
	b.host.mutate(func(next *previewHostState) bool {
		next.boundPages[check] = boundPreviewPage{isCheck: true}
		return true
	})
	fresh := b.snap
	fresh.ID = "snap-fresh"
	if got := b.host.PageHTML(fresh, whiteDesign, check); !strings.Contains(got, "__PLUME_FIT__=520") {
		t.Fatalf("检查用的页面应用最近一次的高度：%.300s", got)
	}
	if b.host.SetFitHeight("", 610) != nil {
		t.Fatal("网页还没生成时没有要执行的动作")
	}
	if got := b.host.PageHTML(fresh, whiteDesign, check); !strings.Contains(got, "__PLUME_FIT__=610") {
		t.Fatalf("生成期间告知的高度应用于随后的检查：%.300s", got)
	}
	if got := b.html(t, b.chat.pg); !strings.Contains(got, "__PLUME_FIT__=520") {
		t.Fatalf("不应影响已经展示的网页：%.300s", got)
	}
}
