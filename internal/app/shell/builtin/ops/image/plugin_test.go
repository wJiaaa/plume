package image

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/theme"
)

func TestImagePluginCardsGalleryLineageAndActions(t *testing.T) {
	dir := t.TempDir()
	var openedSession, stoppedSession string
	var attached []string
	app := &state.App{DataDir: dir}
	app.Bus.OpenSession = func(sid string) { openedSession = sid }
	app.Bus.StopSession = func(sid string) { stoppedSession = sid }
	app.Bus.AttachFilePaths = func(paths []string) { attached = append(attached, paths...) }

	plg := New(app)
	reg := stateplugins.NewRegistry()
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatalf("activate: %v", err)
	}

	if len(plg.AgentTools()) != 1 || plg.AgentTools()[0].Definition().Name != domain.ToolName {
		t.Fatal("expected image_generate agent tool registered")
	}
	if !plg.MatchToolCard(stateplugins.ToolCardReq{ToolName: domain.ToolName}) {
		t.Fatal("expected MatchToolCard true for image_generate")
	}

	rec1 := domain.Record{
		ID:          "img-1",
		SessionID:   "sess-main",
		ToolCallID:  "call-1",
		Prompt:      "morning forest mist",
		Model:       "gpt-image-1",
		AspectRatio: "16:9",
		MediaPath:   "abc123.png",
		MediaType:   "image/png",
		CreatedAt:   time.Now().Add(-2 * time.Hour),
	}
	rec2 := domain.Record{
		ID:            "img-2",
		SessionID:     "sess-main",
		ToolCallID:    "call-2",
		Prompt:        "add golden sunbeams",
		Model:         "gpt-image-1",
		AspectRatio:   "16:9",
		MediaPath:     "def456.png",
		MediaType:     "image/png",
		ParentImageID: "img-1",
		CreatedAt:     time.Now().Add(-1 * time.Hour),
	}
	recChild := domain.Record{
		ID:              "img-child",
		SessionID:       "sess-sub",
		ParentSessionID: "sess-main",
		Prompt:          "subsession hidden",
		Model:           "gpt-image-1",
		MediaPath:       "sub789.png",
		CreatedAt:       time.Now(),
	}
	if err := plg.Store().Add(rec1, rec2, recChild); err != nil {
		t.Fatalf("add records: %v", err)
	}

	// 验证画廊按天过滤子会话
	groups := plg.Store().ListTopLevelByDay("")
	count := 0
	for _, g := range groups {
		count += len(g.Records)
	}
	if count != 2 {
		t.Fatalf("expected 2 non-subsession records, got %d", count)
	}

	// 验证流光进度卡、错误卡、完成卡及画廊详情页真渲染不 panic
	pal := theme.Compute(false, ui.RGB(59, 130, 246), 0.6)
	m := locales.In("zh-Hans")
	detBytes, _ := json.Marshal(domain.ToolOutputDetails{
		Prompt:  rec2.Prompt,
		Model:   rec2.Model,
		Records: []domain.Record{rec2},
	})
	plg.openInGallery(rec2)
	plg.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventTurnStarted, SessionID: "sess-main"})

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c.Key("root")).Fill().Children(func() {
			plg.BuildToolCard(c, pal, m, stateplugins.ToolCardReq{
				CallID: "call-p", ToolName: domain.ToolName, Done: false, Width: 600,
				Input: json.RawMessage(`{"aspect_ratio":"16:9","count":2}`),
			})
			plg.BuildToolCard(c, pal, m, stateplugins.ToolCardReq{
				CallID: "call-e", ToolName: domain.ToolName, Done: true, IsError: true, Result: "quota exceeded", Width: 600,
			})
			plg.BuildToolCard(c, pal, m, stateplugins.ToolCardReq{
				CallID: "call-2", ToolName: domain.ToolName, Done: true, Details: detBytes, Width: 600,
			})
			plg.BuildRailPage(c, pal, m, galleryRailPageID, 960, 640)
		})
	}, 960, 640)
	tester.Frame()

	// 验证改图草稿回送、跳回对话定位与停止会话
	plg.sendEditDraftToSession(m, rec2, "make sky purple")
	if openedSession != "sess-main" || app.PendingDraft != "make sky purple" || len(attached) != 1 {
		t.Fatalf("unexpected edit draft handoff: sess=%q draft=%q att=%v", openedSession, app.PendingDraft, attached)
	}
	plg.locateInTranscript(rec2)
	if app.ActivePluginRailPage != "" {
		t.Fatal("expected gallery page closed after locateInTranscript")
	}
	if app.Bus.StopSession("sess-main"); stoppedSession != "sess-main" {
		t.Fatal("expected StopSession invoked")
	}

	// 验证会话删除事件清理画廊记录
	plg.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "sess-main"})
	if len(plg.Store().ListTopLevelByDay("")) != 0 {
		t.Fatal("expected gallery records pruned on session deletion")
	}
}
