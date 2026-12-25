// searchindex_page_test.go 无头测试网页搜索页：
// 7 大搜索源单选、点未配 Key 源只展开抽屉不破坏生效源、Vault 加密保存自动切换、清除当前源 Key 自动回落内置浏览器与 FocusBind 真失焦。
package searchindex

import (
	"os"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/storage/vault"
	"plume/internal/ui/tokens/theme"
)

func TestWebSearchProvidersSingleSelectVaultKeyAndFocusBind(t *testing.T) {
	dir := t.TempDir()
	v := vault.New(dir)
	store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(dir), v)
	if err != nil {
		t.Fatalf("创建 websearch.SettingsStore 失败：%v", err)
	}

	st := NewWebSearchState()
	host := WebSearchHost{
		Store:   store,
		Reduced: true,
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tavilyFocused := func() bool {
		el := st.KeyHandles[websearch.KeyTavily]
		return el != nil && el.Valid() && ui.Untrack(el.Focused)
	}
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		BuildWebSearchPage(st, host)
		BuildWebSearchOverlays(st, host)
	}, 900, 1100)

	tester.Frame()

	// 1. 验证全部搜索源渲染正确，且默认生效为内置浏览器、顶部无多余状态或警告横幅。
	if len(allProviderSpecs) != len(websearch.ProviderIDs) {
		t.Fatalf("allProviderSpecs 数量应与 ProviderIDs 一致：got=%d want=%d", len(allProviderSpecs), len(websearch.ProviderIDs))
	}
	for i, id := range websearch.ProviderIDs {
		if allProviderSpecs[i].ID != id {
			t.Fatalf("allProviderSpecs[%d] 顺序漂移：got=%q want=%q", i, allProviderSpecs[i].ID, id)
		}
		if _, ok := tester.Find(allProviderSpecs[i].displayName()); !ok {
			t.Fatalf("网页搜索页缺少搜索源 %q，texts=%v", allProviderSpecs[i].displayName(), tester.Texts())
		}
	}
	if got := activeProviderID(st.View); got != websearch.ProviderBrowser {
		t.Fatalf("初始生效源应为内置浏览器，got=%q", got)
	}

	clickBtn := func(name string) {
		t.Helper()
		info, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("找不到按钮 %q，access=%+v", name, tester.AccessAll())
		}
		tester.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	}

	// 2. 点击未配 Key 的 Exa：只展开并聚焦密钥抽屉，不切换当前生效源，也不出现缺密钥告警。
	clickBtn("Exa")
	tester.Frame()
	if st.ExpandedKey != websearch.KeyExa || st.FocusField != "key-exa" {
		t.Fatalf("点击未配置 Key 的搜索源应展开并聚焦其密钥框：expanded=%q focus=%q", st.ExpandedKey, st.FocusField)
	}
	if got := activeProviderID(st.View); got != websearch.ProviderBrowser {
		t.Fatalf("点击未配置 Key 的搜索源不得切换当前生效源：got=%q", got)
	}

	// 3. 通过 FocusField 展开并聚焦 Tavily 密钥抽屉，按 Esc 真失焦。
	st.FocusField = "key-tavily"
	st.Notify()
	tester.Frame()
	if st.ExpandedKey != websearch.KeyTavily || !tavilyFocused() {
		t.Fatalf("设置 FocusField=key-tavily 后 Tavily 密钥抽屉应展开并聚焦：expanded=%q focused=%v", st.ExpandedKey, tavilyFocused())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || tavilyFocused() {
		t.Fatalf("密钥输入框按 Esc 应真失焦：focus=%q focused=%v", st.FocusField, tavilyFocused())
	}

	// 4. 保存 Tavily 密钥 -> 自动收起抽屉并切换 Tavily 为当前源。
	st.DraftKeys[websearch.KeyTavily] = "tvly-secret-123456"
	st.Notify()
	tester.Frame()
	if err := tester.Click("保存 Tavily 密钥"); err != nil {
		t.Fatalf("点击保存 Tavily 密钥失败：%v", err)
	}
	tester.Frame()
	if st.ExpandedKey != "" || activeProviderID(st.View) != websearch.ProviderTavily {
		t.Fatalf("保存 Tavily 密钥后应收起抽屉并选中 Tavily：expanded=%q active=%q", st.ExpandedKey, activeProviderID(st.View))
	}

	// 5. 再保存 Brave Search 密钥 -> 直接切换为 Brave，不报多 Key 歧义；且磁盘绝不含明文。
	if err := tester.Click("配置 Brave Search 密钥"); err != nil {
		t.Fatalf("点击配置 Brave Search 密钥失败：%v", err)
	}
	tester.Frame()
	if st.ExpandedKey != websearch.KeyBrave {
		t.Fatalf("点击后应展开 Brave 密钥抽屉，got=%q", st.ExpandedKey)
	}
	st.DraftKeys[websearch.KeyBrave] = "brv-secret-654321"
	st.Notify()
	tester.Frame()
	if err := tester.Click("保存 Brave Search 密钥"); err != nil {
		t.Fatalf("点击保存 Brave Search 密钥失败：%v", err)
	}
	tester.Frame()
	if activeProviderID(st.View) != websearch.ProviderBrave {
		t.Fatalf("保存 Brave 密钥后应选中 Brave，got=%q", activeProviderID(st.View))
	}

	rawDisk, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("读取 search.json 失败：%v", err)
	}
	if strings.Contains(string(rawDisk), "tvly-secret-123456") || strings.Contains(string(rawDisk), "brv-secret-654321") {
		t.Fatalf("search.json 严禁包含明文 API Key：%s", string(rawDisk))
	}

	// 6. 单选切换：点 Tavily 切到 Tavily，再点 Tavily 仍保持 Tavily（不再取消选中）。
	clickBtn("Tavily")
	tester.Frame()
	if activeProviderID(st.View) != websearch.ProviderTavily {
		t.Fatalf("点击已配置源 Tavily 应切换生效，got=%q", activeProviderID(st.View))
	}
	clickBtn("Tavily")
	tester.Frame()
	if activeProviderID(st.View) != websearch.ProviderTavily {
		t.Fatalf("再次点击已选中源应保持单选选中，got=%q", activeProviderID(st.View))
	}

	// 7. 清除非当前源 Brave 的密钥（二次确认先取消再确认）-> Tavily 保持选中。
	clickBtn("管理 Brave Search 密钥")
	tester.Frame()
	clickBtn("清除 Brave Search 密钥")
	tester.Frame()
	if st.ConfirmClearKey != websearch.KeyBrave || !st.View.Keys[websearch.KeyBrave] {
		t.Fatalf("点击清除密钥应先弹出二次确认而非直接删除：confirm=%q hasKey=%v", st.ConfirmClearKey, st.View.Keys[websearch.KeyBrave])
	}
	clickBtn("取消")
	tester.Frame()
	if st.ConfirmClearKey != "" || !st.View.Keys[websearch.KeyBrave] {
		t.Fatalf("取消后应保留 Brave Search 密钥：confirm=%q hasKey=%v", st.ConfirmClearKey, st.View.Keys[websearch.KeyBrave])
	}

	clickBtn("清除 Brave Search 密钥")
	tester.Frame()
	clickBtn("清除")
	tester.Frame()
	if st.View.Keys[websearch.KeyBrave] || activeProviderID(st.View) != websearch.ProviderTavily {
		t.Fatalf("清除非当前源密钥后 Tavily 应保持选中：hasBrave=%v active=%q", st.View.Keys[websearch.KeyBrave], activeProviderID(st.View))
	}

	// 8. 清除当前生效源 Tavily 的密钥 -> 自动回落至内置浏览器。
	clickBtn("管理 Tavily 密钥")
	tester.Frame()
	clickBtn("清除 Tavily 密钥")
	tester.Frame()
	clickBtn("清除")
	tester.Frame()
	if st.View.Keys[websearch.KeyTavily] || activeProviderID(st.View) != websearch.ProviderBrowser {
		t.Fatalf("清除当前生效源密钥后应回落至内置浏览器：hasTavily=%v active=%q", st.View.Keys[websearch.KeyTavily], activeProviderID(st.View))
	}

	assertNoReactiveIssues(t, tester)
}

func assertNoReactiveIssues(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if got := tester.Untracked(); len(got) != 0 {
		t.Fatalf("期望 Untracked() 为空，实际=%v", got)
	}
	if got := tester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("期望 OwnedWrites() 为空，实际=%v", got)
	}
	if got := tester.StaticEffects(); len(got) != 0 {
		t.Fatalf("期望 StaticEffects() 为空，实际=%v", got)
	}
}
