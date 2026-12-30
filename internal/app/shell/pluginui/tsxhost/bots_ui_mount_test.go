// bots_ui_mount_test.go 实测将外置 com.plumeai.bots 插件的真实 BotsPage/BotsSidebar/BotsHeader TSX 源码
// 经 tsxhost 编译并完成首帧挂载渲染，核验零未知组件、零运行时报错、asset:// 头像解码与 hostedHeader 页头互斥。
package tsxhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/kit"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func resolveExternalBotsPluginDir(t *testing.T) (string, []pluginapi.AssetDigest) {
	t.Helper()
	candidates := []string{}
	if envDir := strings.TrimSpace(os.Getenv("PLUME_BOTS_UI_DIR")); envDir != "" {
		candidates = append(candidates, envDir)
	}
	candidates = append(candidates,
		filepath.Join("..", "..", "..", "..", "..", "..", "plume-plugins-bots-ui", "plugins", "com.plumeai.bots"),
		filepath.Join("..", "..", "..", "..", "..", "..", "plume-plugins", "plugins", "com.plumeai.bots"),
	)
	var pluginDir string
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(abs, "manifest.json")); err == nil {
			pluginDir = abs
			break
		}
	}
	if pluginDir == "" {
		t.Skip("external com.plumeai.bots plugin checkout not present beside repository")
	}
	rawManifest, err := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read bots manifest.json: %v", err)
	}
	var manifest struct {
		UIAssets []pluginapi.AssetDigest `json:"uiAssets"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("parse bots manifest.json: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(manifest.UIAssets))
	for _, entry := range manifest.UIAssets {
		rel := strings.TrimSpace(entry.Path)
		data, err := os.ReadFile(filepath.Join(pluginDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read uiAsset %q: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		assets = append(assets, pluginapi.AssetDigest{
			Path:   rel,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(data)),
		})
	}
	return filepath.Join(pluginDir, "ui"), assets
}

func TestExternalBotsUICompileAndFirstFrameMount(t *testing.T) {
	uiDir, assets := resolveExternalBotsPluginDir(t)

	const pluginID = "com.plumeai.bots"
	var mu sync.Mutex
	var runtimeErrs []string
	var consoleErrs []string
	var listRows []string
	var chatPaneSessions []string

	botsListJSON := json.RawMessage(`{
		"bots": [
			{
				"id": "bot-fox",
				"name": "Fox Partner",
				"avatar": "fox",
				"description": "Helps with architecture review",
				"model": "gpt-5",
				"permission": "auto",
				"sessionId": "sess-bot-fox",
				"createdAt": 1700000000000,
				"pendingSkills": 1
			}
		],
		"metas": {
			"sess-bot-fox": {"preview": "Ready to help", "updatedAt": 1700000001000}
		}
	}`)
	groupsListJSON := json.RawMessage(`{
		"groups": [
			{
				"id": "g0123456789ab",
				"name": "Core Review",
				"members": [{"botId": "bot-fox", "sessionId": "sess-grp-fox"}],
				"owner": "bot-fox",
				"createdAt": 1700000000000,
				"lastAt": 1700000002000,
				"lastAuthor": "bot-fox",
				"lastText": "All green"
			}
		]
	}`)

	newBotsCtrl := func() *Controller {
		return New(Host{
			Lifecycle: SurfaceLifecycleHost{
				StagedUIAssets: func(pid string) (string, string, []pluginapi.AssetDigest, bool) {
					return uiDir, "gen-bots", assets, pid == pluginID
				},
				MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
					return nil, "inst-bots", nil
				},
				InvokeUIRPC: func(_ context.Context, _, _ string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
					switch req.Method {
					case "bots.list":
						return pluginapi.UIRPCResponse{Result: botsListJSON}, nil
					case "bots.groups.list":
						return pluginapi.UIRPCResponse{Result: groupsListJSON}, nil
					case "bots.group.messages":
						return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"epoch":1,"replace":true,"messages":[]}`)}, nil
					case "bots.group.state":
						return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"epoch":1,"rounds":[],"active":false,"lives":{}}`)}, nil
					case "bots.skills.draft":
						return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"draft":null}`)}, nil
					default:
						return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
					}
				},
				Locale: func() string { return "en" },
				OnError: func(_ string, err error) {
					mu.Lock()
					runtimeErrs = append(runtimeErrs, err.Error())
					mu.Unlock()
				},
				OnConsole: func(_, level, msg string) {
					if level == "error" || strings.Contains(strings.ToLower(msg), "unknown component") {
						mu.Lock()
						consoleErrs = append(consoleErrs, level+":"+msg)
						mu.Unlock()
					}
				},
			},
			Interaction: InteractionHost{
				BuildListRow: func(spec pluginsurface.ListRowSpec) {
					title := spec.Title()
					mu.Lock()
					listRows = append(listRows, title)
					mu.Unlock()
					el := ui.Text(func() string { return "Row:" + spec.Title() })
					if spec.OnClick != nil {
						el.OnClick(spec.OnClick)
					}
				},
				Projects: func() []HostProjectInfo {
					return []HostProjectInfo{{ID: "p1", Name: "Plume", Path: "/workspace/plume"}}
				},
				FontSize:       func() float32 { return 14 },
				PermissionMode: func() string { return "auto" },
			},
			Chat: ChatEmbedHost{
				BuildChatPane: func(_, _ string, opts ChatPaneOptions) {
					mu.Lock()
					chatPaneSessions = append(chatPaneSessions, opts.SessionID)
					mu.Unlock()
					ui.Text("BotChatPane:" + opts.SessionID)
					if opts.AboveComposerSlot != nil {
						opts.AboveComposerSlot()
					}
				},
				BuildRequests: func(_, _ string, _ RequestsOptions) {
					ui.Text("BotRequestsReady")
				},
				BuildMarkdown: func(_, _ string, opts MarkdownOptions) bool {
					ui.Text(opts.Source())
					return true
				},
				ModelCatalog: func() ModelCatalogSnapshot {
					return ModelCatalogSnapshot{
						DefaultModel: "gpt-5",
						Models: []kit.ModelPickerOption{
							{ID: "gpt-5", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
						},
					}
				},
			},
		})
	}

	// 1. 宿主托管 page_header 场景：同时挂载 BotsHeader + BotsSidebar + BotsPage(hostedHeader=true)。
	//    BotsPage 内不得重复渲染页内 BotsHeaderBar（即 bots-hdr-cfg-bot 仅出现 1 份，来自 BotsHeader）。
	ctrl := newBotsCtrl()
	defer ctrl.Close()

	specHeader := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-bots",
		SurfaceID: "ext:com.plumeai.bots:header", SlotID: "header",
		SlotKind: pluginapi.UISlotPageHeader, UISlot: uischema.SlotPageHeader,
		Entry: "ui/BotsHeader.tsx",
	}
	specSidebar := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-bots",
		SurfaceID: "ext:com.plumeai.bots:sidebar", SlotID: "sidebar",
		SlotKind: pluginapi.UISlotPageSidebar, UISlot: uischema.SlotPageSidebar,
		Entry: "ui/BotsSidebar.tsx",
	}
	specPageHosted := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-bots",
		SurfaceID: "ext:com.plumeai.bots:bots", SlotID: "bots",
		SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage,
		Entry:          "ui/BotsPage.tsx",
		InitialContext: json.RawMessage(`{"hostedHeader":true,"shown":true}`),
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Column().Children(func() {
			ctrl.Render(specHeader, false)
			ui.Row().Children(func() {
				ctrl.Render(specSidebar, false)
				ctrl.Render(specPageHosted, true)
			})
		})
	}, 960, 640)
	defer tt.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("Row:Fox Partner") && tt.HasText("BotChatPane:sess-bot-fox") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()

	mu.Lock()
	errsCopy := append([]string(nil), runtimeErrs...)
	consCopy := append([]string(nil), consoleErrs...)
	mu.Unlock()
	if len(errsCopy) > 0 || len(consCopy) > 0 {
		t.Fatalf("expected zero TSX runtime/console errors mounting bots UI, runtime=%v console=%v", errsCopy, consCopy)
	}
	if !tt.HasText("Row:Fox Partner") || !tt.HasText("Row:Core Review") {
		t.Fatalf("expected BotsSidebar to render Fox Partner and Core Review rows, texts=%v", tt.Texts())
	}
	if !tt.HasText("BotChatPane:sess-bot-fox") {
		t.Fatalf("expected BotsPage to mount PlumeChatPane for Fox Partner, texts=%v", tt.Texts())
	}

	// 验证 hostedHeader=true 时 BotsPage 隐藏自带 BotsHeaderBar：仅外置 BotsHeader 渲染 1 次 "Fox Partner" 标题文本。
	var headerTitleCount int
	for _, txt := range tt.Texts() {
		if txt == "Fox Partner" {
			headerTitleCount++
		}
	}
	if headerTitleCount != 1 {
		t.Fatalf("expected exactly 1 header title 'Fox Partner' with hostedHeader=true (zero duplicate header), got %d; texts=%v", headerTitleCount, tt.Texts())
	}

	// 切换到群组行，顺带实测 GroupTimeline + GroupComposer（PlumeVirtualList + PlumeComposer）零报错挂载。
	if err := tt.Click("Row:Core Review"); err != nil {
		t.Fatalf("click Row:Core Review: %v", err)
	}
	grpDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(grpDeadline) {
		tt.Frame()
		if tt.HasText("Core Review") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if !tt.HasText("Core Review") {
		t.Fatalf("expected BotsHeader updated to Core Review after group selection, texts=%v", tt.Texts())
	}
	mu.Lock()
	errsAfterGrp := append([]string(nil), runtimeErrs...)
	consAfterGrp := append([]string(nil), consoleErrs...)
	mu.Unlock()
	if len(errsAfterGrp) > 0 || len(consAfterGrp) > 0 {
		t.Fatalf("expected zero TSX runtime/console errors rendering GroupTimeline/GroupComposer, runtime=%v console=%v", errsAfterGrp, consAfterGrp)
	}

	// 验证 asset://avatars/fox.png 头像已被真实解码缓存。
	var foxBmp *ui.Bitmap
	bmpDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(bmpDeadline) {
		if b, ok := ctrl.assetImages.resolve(&ctrl.host, ctrl.baseCtx, pluginID, "asset://avatars/fox.png", 48); ok && b != nil {
			foxBmp = b
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if foxBmp == nil {
		t.Fatal("expected external bots asset://avatars/fox.png decoded cleanly")
	}

	// 2. 非托管页头场景（hostedHeader=false）：单独挂载 BotsPage 应自动显示页内 BotsHeaderBar。
	ctrlInline := newBotsCtrl()
	defer ctrlInline.Close()
	specPageInline := MountSpec{
		PluginID: pluginID, Origin: "local", Generation: "gen-bots",
		SurfaceID: "ext:com.plumeai.bots:bots-inline", SlotID: "bots",
		SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage,
		Entry:          "ui/BotsPage.tsx",
		InitialContext: json.RawMessage(`{"shown":true}`),
	}
	ttInline := mountInteractionTestSurface(t, ctrlInline, specPageInline, 800, 600)
	defer ttInline.Close()
	inlineDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(inlineDeadline) {
		ttInline.Frame()
		if ttInline.HasText("Fox Partner") && ttInline.HasText("BotChatPane:sess-bot-fox") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !ttInline.HasText("Fox Partner") {
		t.Fatalf("expected inline BotsHeaderBar rendered when hostedHeader is absent, texts=%v", ttInline.Texts())
	}
}
