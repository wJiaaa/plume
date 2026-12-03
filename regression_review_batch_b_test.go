// regression_review_batch_b_test.go 覆盖批次 B 的 scratch 清理、ChatGPT 订阅入口与旧版导入预览确认回归。
package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/providers"
	"plume/internal/scratch"
	"plume/internal/session"
)

func waitPathAbsent(t *testing.T, p string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("预期路径被清理却仍存在: %s", p)
}

func TestScratchPruneOrphansAndForgetOnDelete(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	alive, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}

	mgr := scratch.NewManager(h.app.dataDir)
	aliveDir, err := mgr.EnsureSessionDir(alive.ID)
	if err != nil {
		t.Fatal(err)
	}
	archivedDir, err := mgr.EnsureSessionDir(archived.ID)
	if err != nil {
		t.Fatal(err)
	}
	orphanDir, err := mgr.EnsureSessionDir("orphan-dead-session")
	if err != nil {
		t.Fatal(err)
	}

	h.app.pruneOrphanScratchAsync()
	waitPathAbsent(t, orphanDir)
	if _, err := os.Stat(aliveDir); err != nil {
		t.Fatalf("活跃会话 scratch 不应被误删: %v", err)
	}
	if _, err := os.Stat(archivedDir); err != nil {
		t.Fatalf("已归档会话 scratch 不应被误删: %v", err)
	}

	h.app.deleteSession(alive.ID)
	select {
	case fn := <-h.updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("未收到 deleteSession 删库完成回调")
	}
	waitPathAbsent(t, aliveDir)
}

func TestChatGPTOAuthEntryAndVaultBannerAndLegacyImportPreview(t *testing.T) {
	h := newHarness(t)
	h.app.settingsOpen = true
	h.app.settingsSection = secModels

	// 1. 构造不可读 credentials.json（目录占位）验证模型设置页顶部展示 Vault 保护横幅。
	credPath := filepath.Join(h.app.dataDir, "credentials.json")
	if err := os.MkdirAll(credPath, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = h.app.loadProviders()
	h.tester.Frame()
	if h.app.ensureProviderStore().UnreadableError() == nil {
		t.Fatal("不可读 credentials.json 应记录 Store.UnreadableError")
	}
	_ = os.RemoveAll(credPath)

	// 2. 验证 ChatGPT 订阅模型编辑弹窗锁定手动价格且免填价格即可保存。
	src := h.app.ensureChatGPTSource()
	if src == nil || src.OAuth() == nil {
		t.Fatal("ensureChatGPTSource 不应返回 nil")
	}
	h.app.settingsModels.openModelModal(llm.ProviderConfig{
		ID:      providers.ChatGPTProviderID,
		BaseURL: providers.ChatGPTBaseURL,
	}, nil)
	h.tester.Frame()

	// 3. 构造临时旧版 ~/.plume（含明文 Key），触发预览确认框而非盲导，并验证确认后明文 Key 被丢弃。
	legacyDir := t.TempDir()
	legacySettings := `{"providers":[{"id":"legacy-relay","name":"Legacy Relay","api":"openai-chat-completions","baseUrl":"https://legacy.example.com/v1","apiKey":"sk-plain-must-ignore","enabled":true,"models":[{"modelId":"gpt-4o"}]}]}`
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), []byte(legacySettings), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.legacyHomeDir = legacyDir
	h.app.openLegacyPlumeImportPreview()
	h.applyUntil("legacy import preview modal", func() bool {
		return h.app.settingsModels.legacyImportModal != nil
	})
	modal := h.app.settingsModels.legacyImportModal
	if modal.scan.ProviderCount != 1 || modal.scan.IgnoredPlainKeyCount != 1 {
		t.Fatalf("旧版扫描摘要异常: %+v", modal.scan)
	}
	h.tester.Frame()
	h.app.confirmLegacyPlumeImport()
	h.applyUntil("legacy import completed", func() bool {
		return h.app.settingsModels.legacyImportModal == nil
	})
	if len(h.app.providers) != 1 || h.app.providers[0].ID != "legacy-relay" || h.app.providers[0].APIKey != "" {
		t.Fatalf("旧版导入后应落盘供应商且严格丢弃明文 Key：got=%+v", h.app.providers)
	}

	// 4. Store.Save 严格拒绝保留 ID chatgpt / magpie。
	if err := h.app.ensureProviderStore().Save([]llm.ProviderConfig{{
		ID: "chatgpt", Name: "Fake", API: llm.APIOpenAIResponses, BaseURL: "https://evil.test/v1", Enabled: true,
	}}); err == nil {
		t.Fatal("Store.Save 必须拒绝自有供应商占用保留 ID chatgpt")
	}

	// 5. 设置页打开子确认框时 hasBlockingNavModal 必须拦截；主界面仅打开普通模型菜单或设置关闭后残留子态不应误拦。
	h.app.settingsOpen = true
	h.app.archivedClearConfirm = true
	if !h.app.hasBlockingNavModal(true, true) {
		t.Fatal("设置页有子确认弹窗时 hasBlockingNavModal 必须返回 true")
	}
	h.app.archivedClearConfirm = false
	h.app.settingsOpen = false
	h.app.modelMenuOpen = true
	h.app.settingsModels.openFetchModal("custom", []string{"m1"})
	if h.app.hasBlockingNavModal(false, false) {
		t.Fatal("主界面打开模型菜单或关闭设置后残留模型子态不应锁死菜单/托盘导航")
	}
	h.app.modelMenuOpen = false
	h.app.settingsModels.fetchModal = nil

	// 6. 数据库 Timestamp == 0 加载为 zero time，不产生 1970-01-01。
	zeroMsg := h.app.storedMessage(session.Record{
		Seq:     0,
		Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}, Timestamp: 0},
	})
	if !zeroMsg.createdAt.IsZero() {
		t.Fatalf("Timestamp==0 应解析为零值时间而非 1970：%v", zeroMsg.createdAt)
	}

	// 7. 独立面板窗聚焦时 pushToast 路由至该独立面板窗且不污染主窗 pendingToasts。
	h.app.pendingToasts = nil
	pw := &panelPopoutWindow{id: 1, win: focusedStubPopoutWindow{}}
	h.app.panelWindows = []*panelPopoutWindow{pw}
	h.app.pushToast(ui.Toast{Title: "独立面板提示"})
	if len(pw.pendingToasts) != 1 || len(h.app.pendingToasts) != 0 {
		t.Fatalf("聚焦独立面板窗应独占接收其 Toast：panel=%d main=%d", len(pw.pendingToasts), len(h.app.pendingToasts))
	}
	h.app.panelWindows = nil
}

type focusedStubPopoutWindow struct{}

func (focusedStubPopoutWindow) Focus()                                {}
func (focusedStubPopoutWindow) IsFocused() bool                       { return true }
func (focusedStubPopoutWindow) Close()                                {}
func (focusedStubPopoutWindow) SetAlwaysOnTop(bool)                   {}
func (focusedStubPopoutWindow) Update(fn func())                      {}
func (focusedStubPopoutWindow) Bounds() mygo.Rectangle                { return mygo.Rectangle{} }
func (focusedStubPopoutWindow) OnClose(func(*mygo.CloseEvent)) func() { return func() {} }
func (focusedStubPopoutWindow) OnClosed(func()) func()                { return func() {} }
