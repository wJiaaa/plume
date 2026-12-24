// tsx_contract_matrix_test.go 零外部目录依赖地遍历 pluginapi.TSXSupportedSlots() 全矩阵，
// 验证 10 类 TSX 槽位的清单解析、零 WebView 挂载、PlumeHost.info() 注入、实例换代重置与停用清理，
// 并验证 document_viewer 拒绝 TSX 呈现及 builtin code_block 安全回退契约。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestTSXSupportedSlotsContractMatrix(t *testing.T) {
	supported := pluginapi.TSXSupportedSlots()
	if len(supported) != 10 {
		t.Fatalf("expected 10 supported tsx slots, got %d", len(supported))
	}

	tsxSrc := []byte(`
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton } from "mygo/go"
export default function View() {
  const info = PlumeHost.info()
  const [reply, setReply] = createSignal("idle")
  const ping = async () => {
    const res = await PlumeHost.rpc("matrix.ping", { slot: info.slot })
    if (res && res.tag) setReply(res.tag)
  }
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{"matrix:" + info.slot + ":" + info.pluginId}</Text>
      <Text>{"locale:" + info.locale}</Text>
      <Text>{"reply:" + reply()}</Text>
      <PlumeButton text="MatrixPing" tone="primary" size="sm" onClick={() => { void ping() }} />
    </Column>
  )
}
`)
	sum := sha256.Sum256(tsxSrc)
	sumHex := hex.EncodeToString(sum[:])

	for _, kind := range supported {
		kind := kind
		t.Run(string(kind), func(t *testing.T) {
			mgr, rt, wvs := newTestHarness(t)
			var mountCalls atomic.Int32
			var unmountCalls atomic.Int32
			var lastMountKind atomic.Value
			var lastMountSID atomic.Value
			var lastMountSeq atomic.Uint64
			var lastUnmountReason atomic.Value
			var genCounter atomic.Int64
			genCounter.Store(1)

			pluginID := "com.acme.matrix-" + strings.ReplaceAll(string(kind), "_", "-")
			slotID := "slot-" + strings.ReplaceAll(string(kind), "_", "-")
			slotDecl := buildMatrixSlotDecl(kind, slotID)

			rt.mountFn = func(_ context.Context, _ string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				mountCalls.Add(1)
				lastMountKind.Store(req.Kind)
				lastMountSID.Store(req.SurfaceID)
				lastMountSeq.Store(req.MountSeq)
				return json.RawMessage(`{"ok":true}`), "inst:" + pluginID + ":" + strconv.FormatInt(genCounter.Load(), 10), nil
			}
			rt.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
				lastUnmountReason.Store(body.Reason)
				unmountCalls.Add(1)
				return nil
			}
			rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{
					Result: json.RawMessage(`{"tag":"rpc-ok:` + req.Method + `"}`),
				}, nil
			}

			slots := []pluginapi.UISlotDecl{slotDecl}
			if kind == pluginapi.UISlotPageSidebar {
				slots = append([]pluginapi.UISlotDecl{{
					Kind:         pluginapi.UISlotPage,
					ID:           "parent-page",
					Title:        "Parent Page",
					Presentation: pluginapi.PresentationTSX,
					Entry:        "ui/Slot.tsx",
				}}, slots...)
			}
			// 1. 清单解析必须接受该 TSX 槽位。
			manifest := pluginapi.Manifest{
				ManifestVersion: 2,
				ID:              pluginID,
				Version:         "1.0.0",
				DisplayName:     "Matrix Plugin",
				API:             pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 2},
				Runtime:         pluginapi.RuntimeNativeBin,
				Artifacts: map[string]pluginapi.Artifact{
					"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: strings.Repeat("a", 64)},
				},
				UIAssets: []pluginapi.AssetDigest{
					{Path: "ui/Slot.tsx", SHA256: sumHex, Size: int64(len(tsxSrc))},
				},
				UISlots: slots,
			}
			rawManifest, err := json.Marshal(manifest)
			if err != nil {
				t.Fatalf("marshal manifest: %v", err)
			}
			if _, err := pluginapi.ParseManifest(rawManifest); err != nil {
				t.Fatalf("ParseManifest rejected supported tsx slot %s: %v", kind, err)
			}

			uiDir := filepath.Join(t.TempDir(), "ui")
			if err := os.MkdirAll(uiDir, 0o755); err != nil {
				t.Fatalf("mkdir ui: %v", err)
			}
			if err := os.WriteFile(filepath.Join(uiDir, "Slot.tsx"), tsxSrc, 0o600); err != nil {
				t.Fatalf("write Slot.tsx: %v", err)
			}
			rt.mu.Lock()
			rt.staged[pluginID] = stagedFixture{
				dir:    uiDir,
				gen:    "gen-1",
				assets: manifest.UIAssets,
			}
			rt.mu.Unlock()

			catalog := []ExternalSlotEntry{
				{
					PluginID:    pluginID,
					DisplayName: "Matrix Plugin",
					Generation:  "gen-1",
					Origin:      "local",
					Slot:        slotDecl,
				},
			}
			adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
				Manager:   mgr,
				Surfaces:  pluginsurface.NewState(nil),
				CatalogFn: func() []ExternalSlotEntry { return catalog },
			})
			defer adapter.CloseTSXHost()
			if kind == pluginapi.UISlotModal {
				adapter.BindNativeSlots(NativeSlotsHooks{
					IsGenerationAlive: func(pid, _ string) bool { return pid == pluginID },
					ReduceMotion:      func() bool { return true },
				})
				if !adapter.OpenNativeModal(pluginID, slotID) {
					t.Fatalf("OpenNativeModal failed for %s/%s", pluginID, slotID)
				}
			}

			var fallbackCalled atomic.Bool
			var mountOK atomic.Bool
			tt := ui.NewTester(func() {
				pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
				theme.Bind(pal)
				markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
				theme.ApplyContext(pal.Peek())
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					mountOK.Store(renderMatrixTSXSlot(adapter, kind, pluginID, slotID, func() {
						fallbackCalled.Store(true)
					}))
				})
			}, 640, 480)
			defer tt.Close()

			wantHeader := "matrix:" + string(expectedUISlot(kind)) + ":" + pluginID
			if !mountOK.Load() {
				t.Fatalf("expected slot %s mount to return true", kind)
			}
			if fallbackCalled.Load() {
				t.Fatalf("slot %s must not invoke fallback on valid tsx mount", kind)
			}
			if !tt.HasText(wantHeader) {
				t.Fatalf("slot %s missing expected text %q; got=%q", kind, wantHeader, tt.Texts())
			}
			if !tt.HasText("locale:zh-Hans") && !tt.HasText("locale:en") {
				t.Fatalf("slot %s missing PlumeHost.info().locale output; got=%q", kind, tt.Texts())
			}
			if len(*wvs) != 0 {
				t.Fatalf("slot %s created %d webviews, expected 0", kind, len(*wvs))
			}

			// 2. 点击按钮触发 PlumeHost.rpc -> MountUI + InvokeUIRPC。
			if err := tt.Click("MatrixPing"); err != nil {
				t.Fatalf("click MatrixPing on %s: %v", kind, err)
			}
			waitForTestText(t, tt, "reply:rpc-ok:matrix.ping")
			if mountCalls.Load() < 1 {
				t.Fatalf("expected at least 1 MountUI call for %s, got %d", kind, mountCalls.Load())
			}
			if gotKind, _ := lastMountKind.Load().(pluginapi.UISlotKind); gotKind != kind {
				t.Fatalf("MountUI kind mismatch: got=%q want=%q", gotKind, kind)
			}

			// 3. 插件子进程重启重置代际后，再次 RPC 应重新触发一次 MountUI。
			beforeResetMounts := mountCalls.Load()
			genCounter.Add(1)
			adapter.OnPluginInstanceStopped(pluginID, 1)
			if err := tt.Click("MatrixPing"); err != nil {
				t.Fatalf("second click MatrixPing on %s: %v", kind, err)
			}
			wantGen := "inst:" + pluginID + ":2"
			deadline := time.Now().Add(2 * time.Second)
			var mountedSID string
			var mountedSeq uint64
			var identityReady bool
			for time.Now().Before(deadline) {
				tt.Frame()
				if mountCalls.Load() > beforeResetMounts {
					sid, _ := lastMountSID.Load().(string)
					seq := lastMountSeq.Load()
					if sid != "" && seq != 0 {
						// 因为 rt.mountFn 计数发生在宿主提交新代际身份之前，须等到活跃表面表已落盘新代际再发 ui.publish。
						if pid, instGen, activeSeq, _, ok := mgr.activeTSXSurfaceIdentity(sid); ok && pid == pluginID && instGen == wantGen && activeSeq == seq {
							mountedSID = sid
							mountedSeq = seq
							identityReady = true
							break
						}
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mountCalls.Load() <= beforeResetMounts {
				t.Fatalf("expected OnPluginInstanceStopped to reset mounted generation and trigger fresh MountUI for %s", kind)
			}
			if !identityReady || mountedSID == "" || mountedSeq == 0 {
				t.Fatalf("expected active mounted identity gen=%q for %s, got sid=%q seq=%d", wantGen, kind, mountedSID, mountedSeq)
			}
			// 3b. 旧代际与旧序号 ui.publish 必须被拒收，当前有效代际允许投递。
			if mgr.DispatchTSXPublishEvent(pluginID, "inst:"+pluginID+":1", pluginapi.UIPublishBody{
				SurfaceID: mountedSID, Event: "stale.event", MountSeq: mountedSeq,
			}) {
				t.Fatalf("stale instance generation publish must be rejected for %s", kind)
			}
			if mgr.DispatchTSXPublishEvent(pluginID, wantGen, pluginapi.UIPublishBody{
				SurfaceID: mountedSID, Event: "stale.seq", MountSeq: mountedSeq + 99,
			}) {
				t.Fatalf("mismatched mountSeq publish must be rejected for %s", kind)
			}
			if !mgr.DispatchTSXPublishEvent(pluginID, wantGen, pluginapi.UIPublishBody{
				SurfaceID: mountedSID, Event: "live.event", MountSeq: mountedSeq,
			}) {
				t.Fatalf("current generation publish must be delivered for %s", kind)
			}

			// 4. 清理路径验证：对话流 4 类卡片验证 CollectVisibleCardSurfaceIDs 对齐与 MarkCardVisible(false) 离屏卸载；
			// request_card 验证 CleanupRequestCard；其余槽位验证 CleanupPlugin。
			wantReason := ""
			switch kind {
			case pluginapi.UISlotToolCard, pluginapi.UISlotCodeBlock, pluginapi.UISlotAgentDelivery, pluginapi.UISlotConversationCard:
				collected := map[string]struct{}{}
				CollectVisibleCardSurfaceIDs(
					pluginID, []pluginapi.UISlotDecl{slotDecl}, "sess-1",
					map[string]struct{}{"call-1": {}},
					map[int]struct{}{7: {}},
					map[string]struct{}{"card-1": {}},
					map[string]struct{}{"blk-1": {}},
					collected,
				)
				if _, ok := collected[mountedSID]; !ok {
					t.Fatalf("CollectVisibleCardSurfaceIDs missed %q for %s; got=%v", mountedSID, kind, collected)
				}
				mgr.MarkCardVisible(mountedSID, false)
				wantReason = "out_of_viewport"
			case pluginapi.UISlotRequestCard:
				adapter.CleanupRequestCard("req-matrix-1")
				wantReason = "request_settled"
			default:
				if !adapter.CleanupPlugin(pluginID, UnmountAllMountSeq) {
					t.Fatalf("CleanupPlugin(%s) returned false", pluginID)
				}
				wantReason = "plugin_disabled"
			}
			deadline = time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) && unmountCalls.Load() == 0 {
				time.Sleep(10 * time.Millisecond)
			}
			if unmountCalls.Load() == 0 {
				t.Fatalf("expected UnmountUI called after cleanup for %s", kind)
			}
			if gotReason, _ := lastUnmountReason.Load().(string); wantReason != "" && gotReason != wantReason {
				t.Fatalf("unexpected unmount reason for %s: got=%q want=%q", kind, gotReason, wantReason)
			}
			if adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", mountedSID) {
				t.Fatalf("surface %q for %s must not remain alive after cleanup", mountedSID, kind)
			}
		})
	}
}

func TestDocumentViewerRejectsTSXAndBuiltinCodeBlockFallsBack(t *testing.T) {
	mgr, rt, wvs := newTestHarness(t)
	const pluginID = "com.acme.doc-tsx"
	tsxSrc := []byte(`import { Text } from "mygo/ui"; export default function View() { return <Text>should-not-render</Text> }`)
	sum := sha256.Sum256(tsxSrc)
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "Doc.tsx"), tsxSrc, 0o600); err != nil {
		t.Fatalf("write Doc.tsx: %v", err)
	}
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{
		dir: uiDir,
		gen: "gen-doc-1",
		assets: []pluginapi.AssetDigest{
			{Path: "ui/Doc.tsx", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tsxSrc))},
		},
	}
	rt.mu.Unlock()

	catalog := []ExternalSlotEntry{
		{
			PluginID:    pluginID,
			DisplayName: "Doc TSX",
			Generation:  "gen-doc-1",
			Origin:      "local",
			Slot: pluginapi.UISlotDecl{
				Kind:         pluginapi.UISlotDocumentViewer,
				ID:           "pdf",
				Presentation: pluginapi.PresentationTSX,
				Entry:        "ui/Doc.tsx",
				Extensions:   []string{".pdf"},
			},
		},
		{
			PluginID:    "plume.builtin.code",
			DisplayName: "Builtin Code",
			Generation:  "gen-b-1",
			Origin:      "builtin",
			Slot: pluginapi.UISlotDecl{
				Kind:      pluginapi.UISlotCodeBlock,
				ID:        "code",
				Languages: []string{"customlang"},
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	var docFallback, codeFallback atomic.Bool
	var docOK, codeOK bool
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			docOK = adapter.BuildDocumentViewer(stateplugins.DocumentViewerReq{
				ViewerID: "v1",
				FilePath: "/tmp/sample.pdf",
				BuildFallback: func() {
					docFallback.Store(true)
					ui.Text("doc-fallback")
				},
			})
			codeOK = adapter.BuildCodeBlock(stateplugins.CodeBlockReq{
				BlockID:  "b1",
				Language: "customlang",
				Code:     "hello",
				BuildFallback: func() {
					codeFallback.Store(true)
					ui.Text("code-fallback")
				},
			})
		})
	}, 480, 320)
	defer tt.Close()

	if docOK || !docFallback.Load() || !tt.HasText("doc-fallback") {
		t.Fatalf("document_viewer with presentation=tsx must fallback cleanly (ok=%v fallback=%v texts=%q)", docOK, docFallback.Load(), tt.Texts())
	}
	if tt.HasText("should-not-render") {
		t.Fatal("document_viewer must never mount tsx view")
	}
	if codeOK || !codeFallback.Load() || !tt.HasText("code-fallback") {
		t.Fatalf("builtin code_block without native view must fallback cleanly (ok=%v fallback=%v texts=%q)", codeOK, codeFallback.Load(), tt.Texts())
	}
	if len(*wvs) != 0 {
		t.Fatalf("expected 0 webviews created, got %d", len(*wvs))
	}
}

func buildMatrixSlotDecl(kind pluginapi.UISlotKind, slotID string) pluginapi.UISlotDecl {
	decl := pluginapi.UISlotDecl{
		Kind:         kind,
		ID:           slotID,
		Title:        "Matrix " + string(kind),
		Presentation: pluginapi.PresentationTSX,
		Entry:        "ui/Slot.tsx",
	}
	switch kind {
	case pluginapi.UISlotPageSidebar:
		decl.PageID = "parent-page"
	case pluginapi.UISlotToolCard:
		decl.Tools = []string{"matrix_tool"}
	case pluginapi.UISlotRequestCard:
		decl.Tools = []string{"matrix_req"}
	case pluginapi.UISlotCodeBlock:
		decl.Languages = []string{"matrixlang"}
	}
	return decl
}

func expectedUISlot(kind pluginapi.UISlotKind) uischema.SlotKind {
	switch kind {
	case pluginapi.UISlotPage:
		return uischema.SlotPage
	case pluginapi.UISlotPageSidebar:
		return uischema.SlotPageSidebar
	case pluginapi.UISlotPanel:
		return uischema.SlotPanel
	case pluginapi.UISlotSettings:
		return uischema.SlotSettings
	case pluginapi.UISlotModal:
		return uischema.SlotModal
	case pluginapi.UISlotToolCard:
		return uischema.SlotToolCard
	case pluginapi.UISlotRequestCard:
		return uischema.SlotRequestCard
	case pluginapi.UISlotCodeBlock:
		return uischema.SlotCodeBlock
	case pluginapi.UISlotAgentDelivery:
		return uischema.SlotAgentDelivery
	case pluginapi.UISlotConversationCard:
		return uischema.SlotConversationCard
	default:
		return ""
	}
}

func renderMatrixTSXSlot(adapter *ExternalUIAdapter, kind pluginapi.UISlotKind, pluginID, slotID string, fallback func()) bool {
	slotKey := externalSlotKey(pluginID, slotID)
	switch kind {
	case pluginapi.UISlotPage:
		adapter.BuildRailPage(locales.Messages{}, slotKey, 600, 400)
		return true
	case pluginapi.UISlotPageSidebar:
		adapter.BuildRailPageSidebar(locales.Messages{}, stateplugins.PageSidebarReq{
			PageID: externalSlotKey(pluginID, "parent-page"),
		})
		return true
	case pluginapi.UISlotPanel:
		adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{
			Kind: slotKey, TabID: 1, SessionID: "sess-1", PanelW: 500, PanelH: 400, Shown: true,
		})
		return true
	case pluginapi.UISlotSettings:
		adapter.BuildPluginSettingsBody(pluginID)
		return true
	case pluginapi.UISlotModal:
		adapter.BuildNativeSlotOverlays()
		return true
	case pluginapi.UISlotToolCard:
		adapter.BuildToolCard(locales.Messages{}, stateplugins.ToolCardReq{
			SessionID: "sess-1", CallID: "call-1", ToolName: "matrix_tool", Width: 500, BuildFallback: fallback,
		})
		return true
	case pluginapi.UISlotRequestCard:
		return adapter.BuildRequestCard(stateplugins.RequestCardReq{
			SessionID: "sess-1", RequestID: "req-matrix-1", ToolName: "matrix_req", Width: 500, BuildFallback: fallback,
		})
	case pluginapi.UISlotCodeBlock:
		return adapter.BuildCodeBlock(stateplugins.CodeBlockReq{
			SessionID: "sess-1", BlockID: "blk-1", Language: "matrixlang", Code: "graph TD; A-->B", Width: 500, BuildFallback: fallback,
		})
	case pluginapi.UISlotAgentDelivery:
		adapter.BuildDeliveryRow(locales.Messages{}, stateplugins.DeliveryRowReq{
			SessionID: "sess-1", MessageSeq: 7, Width: 500,
		})
		return true
	case pluginapi.UISlotConversationCard:
		return adapter.BuildConversationCard(stateplugins.ConversationCardReq{
			SessionID: "sess-1", PluginID: pluginID, SlotID: slotID, CardID: "card-1", Width: 500, BuildFallback: fallback,
		})
	default:
		return false
	}
}

func waitForTestText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
}
