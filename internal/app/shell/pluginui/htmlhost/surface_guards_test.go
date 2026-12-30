// surface_guards_test.go 验证 htmlhost.Manager 全表面单源手势核验器（声明式/TSX/实例切代/过期拒收）。
package htmlhost

import (
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestNewActivePluginGestureVerifierAllSurfaces(t *testing.T) {
	now := time.Now()
	mgr := NewManager(ManagerConfig{})
	mgr.nowFn = func() time.Time { return now }
	t.Cleanup(mgr.Close)

	activeGen := map[string]string{
		"com.demo.trace": "inst:com.demo.trace:1",
		"com.other.plug": "inst:com.other.plug:1",
	}
	verify := mgr.NewActivePluginGestureVerifier(func(pluginID string) (string, bool) {
		g, ok := activeGen[pluginID]
		return g, ok
	})

	declTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:1", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture: %v", err)
	}
	if verify("com.other.plug", declTok) {
		t.Fatal("cross-plugin gesture verification must fail")
	}
	if !verify("com.demo.trace", declTok) {
		t.Fatal("active-generation declarative gesture must pass")
	}
	if verify("com.demo.trace", declTok) {
		t.Fatal("replayed gesture token must fail")
	}

	tsxMounted := true
	tsxSeq := uint64(9)
	mgr.SetTSXHooks(&TSXHooks{
		Identity: func(surfaceID string) (string, string, uint64, pluginapi.UISlotKind, bool) {
			if surfaceID != "ext:com.demo.trace:trace" || !tsxMounted {
				return "", "", 0, "", false
			}
			return "com.demo.trace", "inst:com.demo.trace:1", tsxSeq, pluginapi.UISlotPanel, true
		},
	})
	tsxTok, err := mgr.IssueTSXGesture("com.demo.trace", "inst:com.demo.trace:1", "ext:com.demo.trace:trace", 9, "export", "")
	if err != nil {
		t.Fatalf("IssueTSXGesture: %v", err)
	}
	tsxMounted = false
	if verify("com.demo.trace", tsxTok) {
		t.Fatal("unmounted TSX surface gesture must fail")
	}
	tsxMounted = true
	if !verify("com.demo.trace", tsxTok) {
		t.Fatal("mounted TSX surface gesture must pass")
	}
	if verify("com.demo.trace", tsxTok) {
		t.Fatal("replayed TSX gesture must fail")
	}

	staleTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:1", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture stale: %v", err)
	}
	activeGen["com.demo.trace"] = "inst:com.demo.trace:2"
	if verify("com.demo.trace", staleTok) {
		t.Fatal("stale instance generation gesture must fail")
	}

	expTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:2", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture expire: %v", err)
	}
	now = now.Add(gestureTokenTTL + time.Second)
	if verify("com.demo.trace", expTok) {
		t.Fatal("expired gesture token must fail")
	}
}
