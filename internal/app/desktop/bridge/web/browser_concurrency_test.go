// browser_concurrency_test.go 验证会话过继、锁态推送和搜索验证页的并发归属。
package web

import (
	"context"
	"errors"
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
	target := ResolvedTarget{Kind: TargetHTTP, URL: "https://example.com"}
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
		p := newBrowserPage(nil, nil, PageBinding{}, nil, "", "", PolicyOptions{}, false)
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

func TestSearchVerificationWaitsForPanelLeaseOffUI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		drv := newFakePageDriver()
		var revealed string
		opened := make(chan struct{}, 1)
		svc := NewService(ServiceOptions{
			PageDriver: drv,
			OnBrowserChange: func() {
				select {
				case opened <- struct{}{}:
				default:
				}
			},
			ActiveSessionID:      func() string { return "demo" },
			PostUI:               func(fn func()) { fn() },
			OnBrowserRevealPanel: func(sid string) { revealed = sid },
		})
		defer svc.Close()
		lease := Lease{PluginID: BrowserPluginID, InstanceGen: 7}
		surf := browserPanelSlotSurface + ":1"
		svc.RegisterLease(Lease{PluginID: PreviewPluginID, InstanceGen: 9})
		svc.SearchRunner().handoffVerificationToPanel("https://www.google.com/sorry/")
		synctest.Wait()
		if revealed != "demo" || len(drv.browserReqs) != 0 {
			t.Fatalf("面板登记前不得开页，session=%q requests=%d", revealed, len(drv.browserReqs))
		}
		svc.EnsureSurfaceMountSeq(lease, surf, true)
		svc.browserMgr.BindSurfaceWindowKey("demo", surf, "main", true, false)
		<-opened
		synctest.Wait()
		if len(drv.browserReqs) != 1 {
			t.Fatalf("验证页建页次数 = %d", len(drv.browserReqs))
		}
		binding := drv.browserReqs[0].Binding
		if binding.Lease != lease || binding.SurfaceID != surf || binding.SessionID != "demo" {
			t.Fatalf("验证页归属错误 %+v", binding)
		}
		svc.RevokeLease(lease)
		if len(svc.browserMgr.ListTabs("demo")) != 0 || !drv.browserHandles[0].closed.Load() {
			t.Fatal("验证页未随租约撤销")
		}
	})
}
