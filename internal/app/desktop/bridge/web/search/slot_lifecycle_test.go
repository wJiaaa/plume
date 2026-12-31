// slot_lifecycle_test.go 在无头桌面上验证后台网页槽位的会话归属、清场、销毁时机与并发上限。
package search

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/core/agent/runtime/websearch"
)

const slotTestTimeout = 10 * time.Second

func TestMain(m *testing.M) {
	if os.Getenv("PLUME_TEST_SEARCH_SLOTS") == "1" {
		os.Exit(apptest.Run(m))
	}
	os.Exit(m.Run())
}

func TestBackgroundSlotLifecycle(t *testing.T) {
	// 无头桌面要接管整个进程，放进子进程跑，不影响同包其他测试。
	if !mygo.App.IsReady() {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=60s")
		cmd.Env = append(os.Environ(), "PLUME_TEST_SEARCH_SLOTS=1", "MYGO_LOCALE=en")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("无头桌面上的槽位测试失败 %v\n%s", err, out)
		}
		return
	}
	t.Run("抓取每次用新的临时会话且取消后销毁", testRenderSlotIsDisposable)
	t.Run("抓取超时后销毁", testRenderSlotDestroyedOnTimeout)
	t.Run("搜索槽保留共用会话且归还时回到空白页", testSearchSlotReturnsBlank)
	t.Run("同时存活的后台页面不超过两个", testSlotsNeverExceedLimit)
}

// slotHost 记录渲染池向宿主要过的每一个后台页面。
type slotHost struct {
	mu      sync.Mutex
	opts    []mygo.WebViewOptions
	views   []*mygo.WebView
	created chan int
	shared  *mygo.Session
}

func (h *slotHost) at(i int) (mygo.WebViewOptions, *mygo.WebView) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.opts[i], h.views[i]
}

func (h *slotHost) counts() (made, alive int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, v := range h.views {
		if !v.IsDestroyed() {
			alive++
		}
	}
	return len(h.views), alive
}

func (h *slotHost) waitCreated(t *testing.T) int {
	t.Helper()
	select {
	case i := <-h.created:
		return i
	case <-time.After(slotTestTimeout):
		t.Fatal("后台页面一直没有创建")
		return -1
	}
}

func newSlotTestRunner(t *testing.T) (*Runner, *slotHost) {
	t.Helper()
	win := mygo.NewWindow(mygo.WindowOptions{Hidden: true, Content: ui.View(func() { ui.Box() })})
	t.Cleanup(win.Destroy)
	host := &slotHost{created: make(chan int, 16), shared: mygo.NewSession("search-slot-test")}
	runner := NewRunner(Deps{
		BrowserSession: func() *mygo.Session { return host.shared },
		ResolveWebViewFactory: func() webpage.WebViewFactory {
			return func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
				wv, err := win.NewWebView(opts)
				if err != nil {
					return nil, err
				}
				host.mu.Lock()
				host.opts = append(host.opts, opts)
				host.views = append(host.views, wv)
				idx := len(host.views) - 1
				host.mu.Unlock()
				host.created <- idx
				return wv, nil
			}
		},
	})
	t.Cleanup(runner.Close)
	return runner, host
}

func waitSlotCall(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(slotTestTimeout):
		t.Fatal("后台页面调用一直没有返回")
		return nil
	}
}

func startRender(ctx context.Context, r *Runner, target string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := r.RenderPage(ctx, target)
		done <- err
	}()
	return done
}

func startSearch(ctx context.Context, r *Runner, query string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := r.Search(ctx, websearch.SearchRequest{Query: query})
		done <- err
	}()
	return done
}

func testRenderSlotIsDisposable(t *testing.T) {
	runner, host := newSlotTestRunner(t)
	var sessions []*mygo.Session
	for range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		done := startRender(ctx, runner, "https://example.com/article")
		opts, view := host.at(host.waitCreated(t))
		if opts.Page.Session == nil || !opts.Page.Session.IsEphemeral() {
			t.Error("抓取网页必须用临时会话，不能带上内置浏览器的登录状态")
		}
		sessions = append(sessions, opts.Page.Session)
		cancel()
		if err := waitSlotCall(t, done); !errors.Is(err, context.Canceled) {
			t.Errorf("取消后应返回 context.Canceled，得到 %v", err)
		}
		if !view.IsDestroyed() {
			t.Error("取消后临时页面必须销毁")
		}
	}
	if sessions[0] == sessions[1] {
		t.Error("两次抓取不能共用一份会话")
	}
	if len(runner.pool) != 0 || len(runner.sem) != 0 {
		t.Errorf("抓取页面不能留在池里：空闲 %d，占用 %d", len(runner.pool), len(runner.sem))
	}
}

func testRenderSlotDestroyedOnTimeout(t *testing.T) {
	runner, host := newSlotTestRunner(t)
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()
	done := startRender(ctx, runner, "https://example.com/slow")
	_, view := host.at(host.waitCreated(t))
	if err := waitSlotCall(t, done); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时后应返回 DeadlineExceeded，得到 %v", err)
	}
	if !view.IsDestroyed() || len(runner.sem) != 0 {
		t.Fatal("超时后临时页面必须销毁并让出名额")
	}
}

func testSearchSlotReturnsBlank(t *testing.T) {
	runner, host := newSlotTestRunner(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := startSearch(ctx, runner, "go generics")
	opts, view := host.at(host.waitCreated(t))
	if opts.Page.Session != host.shared {
		t.Fatal("搜索要保留共用会话，用户过完人机验证后靠它继续")
	}
	cancel()
	if err := waitSlotCall(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回 context.Canceled，得到 %v", err)
	}
	if view.IsDestroyed() || view.Page().URL() != "about:blank" {
		t.Fatalf("搜索槽归还后应停在空白页，当前 %q", view.Page().URL())
	}

	ctx, cancel = context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()
	if err := waitSlotCall(t, startSearch(ctx, runner, "go iterators")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时后应返回 DeadlineExceeded，得到 %v", err)
	}
	if made, _ := host.counts(); made != 1 {
		t.Fatalf("第二次搜索应复用空闲槽，共创建 %d 个页面", made)
	}
}

func testSlotsNeverExceedLimit(t *testing.T) {
	runner, host := newSlotTestRunner(t)
	runTwo := func(start func(context.Context, *Runner, string) <-chan error, input string) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first, second := start(ctx, runner, input), start(ctx, runner, input)
		host.waitCreated(t)
		host.waitCreated(t)

		blockedCtx, blockedCancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer blockedCancel()
		before, _ := host.counts()
		if err := waitSlotCall(t, start(blockedCtx, runner, input)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("第三个调用应排队到超时，得到 %v", err)
		}
		if made, alive := host.counts(); made != before || alive > maxSearchSlots {
			t.Errorf("同时存活的后台页面超过上限：新建 %d，存活 %d", made-before, alive)
		}
		cancel()
		_ = waitSlotCall(t, first)
		_ = waitSlotCall(t, second)
	}
	runTwo(startSearch, "go generics")
	runTwo(startRender, "https://example.com/article")
	if _, alive := host.counts(); alive > maxSearchSlots {
		t.Errorf("收尾后仍有 %d 个后台页面", alive)
	}
}
