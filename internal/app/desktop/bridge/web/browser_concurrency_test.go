// browser_concurrency_test.go 验证会话过继、锁态推送和搜索验证页的并发归属。
package web

import (
	"context"
	"errors"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestMigrateSessionDuringPageCreation(t *testing.T) {
	drv := newFakePageDriver()
	mgr := NewBrowserManager(nil, drv, nil)
	defer mgr.CloseAll()
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	drv.onBrowserCreate = func(_ context.Context, req BrowserPageCreateRequest) (BrowserPageHandle, error) {
		started <- struct{}{}
		<-release
		return newFakeBrowserPageHandle(req.Binding, req.Target.URL, ""), nil
	}
	target := webpage.ResolvedTarget{Kind: webpage.TargetHTTP, URL: "https://example.com"}
	results := map[string]chan error{}
	for _, sid := range []string{"draft", "dest", "other"} {
		done := make(chan error, 1)
		results[sid] = done
		go func() {
			_, _, err := mgr.OpenTab(t.Context(), sid, target, true, false)
			done <- err
		}()
	}
	for range results {
		<-started
	}
	migrated := mgr.MigrateSession("draft", "dest")
	close(release)
	if !migrated {
		t.Fatal("未迁移草稿池")
	}
	if err := <-results["draft"]; !errors.Is(err, ErrTabNotFound) {
		t.Errorf("旧归属的建页结果未失效，err=%v", err)
	}
	if err := <-results["other"]; err != nil {
		t.Errorf("无关会话建页被中断，err=%v", err)
	}
	if err := <-results["dest"]; err != nil {
		t.Fatal(err)
	}
	tabs := mgr.ListTabs("dest")
	if len(tabs) != 2 {
		t.Fatalf("目标会话标签数 = %d", len(tabs))
	}
	for _, tab := range tabs {
		if tab.Creating {
			t.Fatalf("迁移后标签 %s 仍在等待旧建页请求", tab.ID)
		}
		if _, h, err := mgr.ResolveHandle(t.Context(), "dest", tab.ID, false); err != nil || h == nil {
			t.Fatalf("迁入标签无法建页，err=%v", err)
		}
	}
}

func TestBrowserLockPushDrainsFinalUnlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newBrowserPage(nil, nil, webpage.PageBinding{}, nil, "", "", webpage.PolicyOptions{}, false)
		defer p.Close()
		var last atomic.Pointer[string]
		p.evalFn = func(_ context.Context, code string) (any, error) {
			last.Store(&code)
			return nil, nil
		}
		var senders sync.WaitGroup
		for range 8 {
			senders.Go(func() {
				for range 100 {
					p.pushLockOverlayAsync(AgentLockState{Locked: true})
				}
			})
		}
		senders.Wait()
		p.pushLockOverlayAsync(AgentLockState{})
		synctest.Wait()
		if p.lockPushBusy.Load() || p.lockPushPending.Load() != nil {
			t.Fatal("锁态推送未排空")
		}
		if got := last.Load(); got == nil || !strings.Contains(*got, `"locked":false`) {
			t.Fatal("最终解锁未送达")
		}
	})
}

func TestGoogleSearchNavigationDomainBoundary(t *testing.T) {
	policy := &slotNavPolicy{engineID: "google"}
	for _, host := range []string{"google.com", "www.google.co.uk", "accounts.google.com.tw", "www.google.co.jp", "news.google.de"} {
		if !allowSearchSlotNavigation(policy, "https://"+host+"/") {
			t.Errorf("拒绝合法主机 %s", host)
		}
	}
	for _, host := range []string{"evil.google.attacker.com", "notgoogle.com", "google.com.example.org", "google.invalid", "google.co.example", "www.gstatic.com"} {
		if allowSearchSlotNavigation(policy, "https://"+host+"/") {
			t.Errorf("放行非 Google 搜索主机 %s", host)
		}
	}
}

func TestSearchVerificationDelegatesToAuthoritativeCallback(t *testing.T) {
	var (
		gotSID    string
		gotTarget webpage.ResolvedTarget
		calls     int
		onUI      bool
	)
	svc := NewService(ServiceOptions{
		PageDriver:      newFakePageDriver(),
		ActiveSessionID: func() string { return "demo" },
		PostUI: func(fn func()) {
			onUI = true
			fn()
			onUI = false
		},
		OnOpenVerificationTab: func(sid string, target webpage.ResolvedTarget) {
			if !onUI {
				t.Error("OnOpenVerificationTab 必须在 PostUI 主线程上下文调用")
			}
			calls++
			gotSID = sid
			gotTarget = target
		},
	})
	defer svc.Close()

	svc.SearchRunner().handoffVerificationToPanel("javascript:alert(1)")
	if calls != 0 {
		t.Fatalf("非 http/https 地址不得触发验证页回调，calls=%d", calls)
	}
	svc.SearchRunner().handoffVerificationToPanel("https://www.google.com/sorry/")
	if calls != 1 || gotSID != "demo" || gotTarget.Kind != webpage.TargetHTTP || gotTarget.URL != "https://www.google.com/sorry/" {
		t.Fatalf("权威验证页回调参数不符：calls=%d sid=%q target=%+v", calls, gotSID, gotTarget)
	}
	svc.SearchRunner().SetEnabled(false)
	svc.SearchRunner().handoffVerificationToPanel("https://www.google.com/sorry/")
	if calls != 1 {
		t.Fatalf("搜索器停用后不得再触发验证页回调，calls=%d", calls)
	}
}
