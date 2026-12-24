package sessionctl

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	"plume/internal/infra/storage/atomicfile"
)

func TestBuildDiagnosticBundleZipFullTreeAndRedaction(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	homeDir := "/home/tester"
	dataDir := filepath.Join(tmp, "plume-data")
	logsDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}

	secret := "sk-ant-9876543210abcdefghij"
	if err := atomicfile.WritePrivate(
		filepath.Join(logsDir, "plume.log"),
		[]byte("2026-12-24T10:00:00Z [host] error loading "+homeDir+"/.env with Bearer "+secret+"\n"),
	); err != nil {
		t.Fatalf("write plume.log: %v", err)
	}
	if err := atomicfile.WritePrivate(
		filepath.Join(logsDir, "crash.log"),
		[]byte("panic: crash at "+homeDir+"/work/app.go token="+secret+"\n"),
	); err != nil {
		t.Fatalf("write crash.log: %v", err)
	}

	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:   homeDir + "/work/plume",
		Title: "主会话 " + homeDir + "/work",
		Model: "anthropic/claude-sonnet",
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	sub, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.subagents",
		CWD:      homeDir + "/work/plume",
		Title:    "子智能体定位",
		Model:    "anthropic/claude-haiku",
	})
	if err != nil {
		t.Fatalf("create subagent: %v", err)
	}
	side, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.side-chat",
		CWD:      homeDir + "/work/plume",
		Title:    "侧边讨论",
		Model:    "openai/gpt-5",
	})
	if err != nil {
		t.Fatalf("create sidechat: %v", err)
	}
	spawned, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:       "派生任务",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: root.ID, Name: "worker"},
	})
	if err != nil {
		t.Fatalf("create spawned: %v", err)
	}
	unrelated, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "绝密私人对话",
	})
	if err != nil {
		t.Fatalf("create unrelated: %v", err)
	}

	if err := store.SaveContext(ctx, root.ID, session.ContextRecord{
		Stop: &session.TurnStop{
			Reason: session.StopReasonError,
			Error:  "upstream failed for " + homeDir + " api_key=" + secret,
		},
	}); err != nil {
		t.Fatalf("save context: %v", err)
	}
	if err := store.Append(ctx, root.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1000,
		Content:   []llm.Content{{Type: "text", Text: "排查 " + homeDir + "/repo 问题"}},
	}); err != nil {
		t.Fatalf("append root: %v", err)
	}
	if err := store.Append(ctx, sub.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1100,
		Content:   []llm.Content{{Type: "text", Text: "子任务读取 " + homeDir + "/.env token=" + secret}},
	}); err != nil {
		t.Fatalf("append sub: %v", err)
	}
	if err := store.Append(ctx, side.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1200,
		Content:   []llm.Content{{Type: "text", Text: "侧边聊天核对 " + homeDir + "/notes.md"}},
	}); err != nil {
		t.Fatalf("append side: %v", err)
	}
	if err := store.Append(ctx, unrelated.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1300,
		Content:   []llm.Content{{Type: "text", Text: "绝密私人内容不应泄漏"}},
	}); err != nil {
		t.Fatalf("append unrelated: %v", err)
	}
	if _, _, err := store.AppendTraceEvent(ctx, session.TraceEvent{
		SessionID: sub.ID,
		At:        1150,
		Turn:      1,
		Source:    "retry",
		Status:    "error",
		Summary:   "retry failed",
		Detail:    "Authorization: Bearer " + secret,
	}); err != nil {
		t.Fatalf("append sub trace: %v", err)
	}

	dstZip := filepath.Join(tmp, "out", "bundle.zip")
	res, err := BuildDiagnosticBundleZip(ctx, dstZip, DiagnosticBundleInput{
		Store:         store,
		SessionID:     side.ID, // 从侧边聊天触发，验证自动归约到根会话
		DataDir:       dataDir,
		HomeDir:       homeDir,
		AppVersion:    "0.3.16",
		UpdateChannel: "stable",
		Prefs: DiagnosticPrefsSnapshot{
			PermissionMode:   "auto",
			DefaultModel:     "anthropic/claude-sonnet",
			ThinkingEffort:   "medium",
			Locale:           "zh-Hans",
			UpdateChannel:    "stable",
			SplitViewEnabled: true,
		},
		Plugins: []DiagnosticPluginInfo{
			{ID: "plume.subagents", Version: "1.0.0", Origin: "builtin", DesiredEnabled: true, Phase: "ready", Status: "enabled"},
		},
		CollabTasks: []delivery.TaskRecord{
			{
				ID:              "task-1",
				ParentSessionID: root.ID,
				ChildSessionID:  sub.ID,
				Origin:          delivery.TaskOriginLocal,
				Agent:           "research",
				State:           delivery.TaskFailed,
				StopReason:      delivery.TaskStopError,
				Error:           "failed at " + homeDir + "/work token=" + secret,
			},
			{
				ID:              "task-other",
				ParentSessionID: unrelated.ID,
				State:           delivery.TaskDone,
			},
		},
		BgJobs: []bgjobs.JobSnapshot{
			{
				ID:        "job-1",
				SessionID: root.ID,
				Command:   "curl -H 'Authorization: Bearer " + secret + "' " + homeDir + "/api",
				CWD:       homeDir + "/work/plume",
				Status:    bgjobs.StatusRunning,
			},
			{
				ID:        "job-other",
				SessionID: unrelated.ID,
				Command:   "echo secret",
			},
		},
		NativeUIDiagCounts: map[string]int{root.ID: 2},
		Now:                time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("BuildDiagnosticBundleZip: %v", err)
	}
	if res.RootSessionID != root.ID || res.TotalSessions != 3 || res.SubagentCount != 1 || res.SideChatCount != 1 {
		t.Fatalf("unexpected bundle result counts: %+v", res)
	}
	if res.RelatedCount != 1 || res.CollabTaskCount != 1 || res.BgJobCount != 1 || !res.HasPlumeLog || !res.HasCrashLog {
		t.Fatalf("unexpected bundle metadata counts: %+v", res)
	}

	zr, err := zip.OpenReader(dstZip)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer func() { _ = zr.Close() }()

	files := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %s: %v", f.Name, err)
		}
		files[f.Name] = data
	}

	for _, name := range []string{"manifest.json", "summary.md", "timeline.json", "session.db", "logs/plume.log", "logs/crash.log"} {
		if len(files[name]) == 0 {
			t.Fatalf("missing or empty zip entry %q", name)
		}
	}

	// 校验所有文本载荷均彻底清除敏感凭据、本机家目录与无关私人会话。
	for _, name := range []string{"manifest.json", "summary.md", "timeline.json", "logs/plume.log", "logs/crash.log"} {
		text := string(files[name])
		if strings.Contains(text, secret) {
			t.Fatalf("zip entry %s leaked secret token", name)
		}
		if strings.Contains(text, homeDir) {
			t.Fatalf("zip entry %s leaked homeDir", name)
		}
		if strings.Contains(text, "绝密私人") || strings.Contains(text, "task-other") || strings.Contains(text, "job-other") {
			t.Fatalf("zip entry %s leaked unrelated session data", name)
		}
	}
	if !strings.Contains(string(files["logs/plume.log"]), redact.Placeholder) || !strings.Contains(string(files["logs/plume.log"]), redact.HomePlaceholder) {
		t.Fatalf("plume.log missing expected redaction placeholders: %s", string(files["logs/plume.log"]))
	}

	var manifest diagnosticManifest
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if manifest.RootSessionID != root.ID || len(manifest.Sessions) != 3 || len(manifest.RelatedSessions) != 1 || manifest.RelatedSessions[0].ID != spawned.ID {
		t.Fatalf("manifest session graph mismatch: %+v", manifest)
	}

	var timeline []diagnosticTimelineEntry
	if err := json.Unmarshal(files["timeline.json"], &timeline); err != nil {
		t.Fatalf("unmarshal timeline.json: %v", err)
	}
	seenRoles := map[string]bool{}
	for i, ev := range timeline {
		seenRoles[ev.SessionRole] = true
		if i > 0 && ev.At < timeline[i-1].At {
			t.Fatalf("timeline not sorted by timestamp: idx=%d prev=%d cur=%d", i, timeline[i-1].At, ev.At)
		}
	}
	for _, role := range []string{"main", "subagent", "side-chat"} {
		if !seenRoles[role] {
			t.Fatalf("merged timeline missing role %q: %+v", role, seenRoles)
		}
	}

	// 解出 session.db 并核验可直接经 session.Open 打开且完整保留主会话+子智能体+侧边聊天。
	extractedDB := filepath.Join(tmp, "extracted.db")
	if err := atomicfile.WritePrivate(extractedDB, files["session.db"]); err != nil {
		t.Fatalf("write extracted db: %v", err)
	}
	reopened, err := session.Open(ctx, extractedDB)
	if err != nil {
		t.Fatalf("open extracted session.db: %v", err)
	}
	defer reopened.Close()

	treeSums, err := reopened.ListWithChildren(ctx, root.ID)
	if err != nil || len(treeSums) != 3 {
		t.Fatalf("extracted db should contain 3 tree sessions, got=%d err=%v", len(treeSums), err)
	}
	if _, err := reopened.Get(ctx, unrelated.ID); err == nil {
		t.Fatal("extracted db must not contain unrelated session")
	}
}

func TestExportSessionDiagnosticControllerAsyncFlow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "异步诊断测试"})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	sub, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: root.ID, Owner: "plume.subagents", Title: "子代理"})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	side, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: root.ID, Owner: "plume.side-chat", Title: "侧聊"})
	if err != nil {
		t.Fatalf("create side: %v", err)
	}

	dispatched := make(chan func(), 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dataDir,
		Store:    store,
		Dispatch: func(fn func()) { dispatched <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	dstZip := filepath.Join(tmp, "exported-diag.zip")
	app := &state.App{
		RT:       rt,
		DataDir:  dataDir,
		Sessions: []session.Summary{root, sub, side},
		Host: state.HostBridgeState{
			SaveFileDialog: func(opts mygo.SaveDialogOptions) (string, error) {
				if !strings.HasSuffix(opts.DefaultPath, ".zip") {
					t.Errorf("expected .zip default path, got %q", opts.DefaultPath)
				}
				return dstZip, nil
			},
		},
	}
	ctrl := New(app)
	ctrl.Deps.AppVersionString = func() string { return "0.3.16" }
	ctrl.Deps.PluginCatalogSnapshot = func() []DiagnosticPluginInfo { return nil }

	ctrl.ExportSessionDiagnostic(side.ID)

	select {
	case fn := <-dispatched:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ExportSessionDiagnostic dispatch")
	}

	if _, err := os.Stat(dstZip); err != nil {
		t.Fatalf("expected diagnostic zip at %s: %v", dstZip, err)
	}
	if len(app.PendingToasts) == 0 {
		t.Fatal("expected success toast after exporting diagnostic bundle")
	}
	lastToast := app.PendingToasts[len(app.PendingToasts)-1]
	if lastToast.Type != "success" {
		t.Fatalf("expected success toast, got %+v", lastToast)
	}
}
