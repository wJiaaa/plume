package pullrequests

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/tokens/theme"
)

type mockClient struct {
	mu        sync.Mutex
	verifyErr error
	reviewErr error
	identity  forge.Identity
	prs       []forge.PRSummary
	details   map[int]forge.PRDetail
	submitted []forge.ReviewRequest
}

func (m *mockClient) Platform() forge.Platform { return forge.PlatformGitHub }
func (m *mockClient) Verify(context.Context) (forge.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.verifyErr != nil {
		return forge.Identity{}, m.verifyErr
	}
	return m.identity, nil
}
func (m *mockClient) ListPRs(context.Context, string) ([]forge.PRSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]forge.PRSummary(nil), m.prs...), nil
}
func (m *mockClient) GetDetail(_ context.Context, _ string, num int, _, _ bool) (forge.PRDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.details[num]; ok {
		return d, nil
	}
	return forge.PRDetail{}, errors.New("not found")
}
func (m *mockClient) SubmitReview(_ context.Context, req forge.ReviewRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.submitted = append(m.submitted, req)
	return m.reviewErr
}

func TestPRPageReviewIsolationConfirmFailurePreservesDraftAndAgentHandoff(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{DataDir: dir, Input: "原有用户草稿"}
	a.Bus.StartTurn = nil

	mc := &mockClient{
		identity: forge.Identity{Username: "reviewer", DisplayName: "Reviewer"},
	}
	p := New(a)
	p.SetTestOverrides(func(forge.ClientOptions) (forge.Client, error) { return mc, nil }, nil, time.Now)
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer func() { _ = p.Deactivate(context.Background()) }()

	// 1. 验证注册 read_pull_request 且启用态放行
	if len(p.AgentTools()) != 1 || p.AgentTools()[0].Definition().Name != domain.ToolReadPullRequest {
		t.Fatalf("expected read_pull_request tool, got %+v", p.AgentTools())
	}
	if !p.AllowToolForSession("s1", domain.ToolReadPullRequest) {
		t.Fatal("expected read_pull_request allowed while enabled")
	}

	acct, err := p.Service().VerifyAndSaveAccount(context.Background(), domain.AccountDraft{
		Platform: forge.PlatformGitHub, BaseURL: "https://github.com", Token: "pat_123456", Label: "公司 GitHub",
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	pr10 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitHub", Platform: forge.PlatformGitHub, BaseURL: "https://github.com",
		RepoFullName: "acme/core", Number: 10, Title: "Fix deadlock", Author: "bob",
		HeadBranch: "fix/deadlock", BaseBranch: "main", UpdatedAt: now,
		Groups: []forge.PRGroup{forge.GroupWaitingReview}, Checks: forge.CheckFailure,
	}
	pr11 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitHub", Platform: forge.PlatformGitHub, BaseURL: "https://github.com",
		RepoFullName: "acme/core", Number: 11, Title: "Add cache", Author: "reviewer",
		HeadBranch: "feat/cache", BaseBranch: "main", UpdatedAt: now.Add(-time.Minute),
		Groups: []forge.PRGroup{forge.GroupAuthored}, Checks: forge.CheckSuccess,
	}
	mc.prs = []forge.PRSummary{pr10, pr11}
	mc.details = map[int]forge.PRDetail{
		10: {
			Summary: pr10, Body: "Fix lock ordering.",
			Checks:   []forge.CheckItem{{Name: "unit-test", Status: "completed", Conclusion: forge.CheckFailure}},
			Comments: []forge.PRComment{{ID: "1", Author: "alice", Body: "Looks close!"}},
			Diff: forge.PRDiff{
				TotalFiles: 1,
				Files:      []forge.DiffFile{{Path: "lock.go", Status: 'M', Added: 2, Removed: 1, Patch: "@@ -1 +1,2 @@\n-old\n+new1\n+new2"}},
			},
		},
		11: {Summary: pr11, Body: "Cache layer."},
	}
	p.Service().RefreshAll(context.Background())

	msg := locales.In("zh-Hans")
	pages := p.RailPages(msg)
	if len(pages) != 1 || pages[0].BadgeCount != 1 {
		t.Fatalf("expected 1 rail page with badge 1, got %+v", pages)
	}

	// 2. 宽窗无头渲染：验证三分组、详情、diffstream 文件行均正确呈现
	pal := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(pal.Shell)
		p.BuildRailPage(c, pal, msg, domain.RailPageID, 1080, 720)
	}, 1080, 720)
	tester.Frame()

	for _, want := range []string{"等你审查", "由我创建", "Fix deadlock", "Fix lock ordering.", "unit-test", "Looks close!", "lock.go"} {
		if !tester.HasText(want) {
			t.Fatalf("wide PR page missing %q, texts=%q", want, tester.Texts())
		}
	}

	// 3. 按 PR 隔离草稿 + 请求修改空理由拦截 + 切 PR 防串发 + 失败保留草稿
	p.requestReviewConfirm(nil, msg, pr10, forge.ActionRequestChanges)
	p.uiMu.Lock()
	hasConfirmEmpty := p.pendingConfirm != nil
	errEmpty := p.reviewDraftLocked(pr10.Key()).errText
	p.uiMu.Unlock()
	if hasConfirmEmpty || !strings.Contains(errEmpty, "理由") {
		t.Fatalf("empty request-changes must be rejected inline, confirm=%v err=%q", hasConfirmEmpty, errEmpty)
	}

	p.SetDraftBodyFor(pr10.Key(), "请补充边界单测")
	p.SetDraftBodyFor(pr11.Key(), "PR11 独立草稿")
	if p.DraftBodyFor(pr10.Key()) != "请补充边界单测" || p.DraftBodyFor(pr11.Key()) != "PR11 独立草稿" {
		t.Fatal("drafts must stay isolated per PR")
	}

	// 弹出 PR #10 确认框后，模拟切换到 PR #11，验证确认弹窗和最终提交仍精确绑定 PR #10！
	p.requestReviewConfirm(nil, msg, pr10, forge.ActionRequestChanges)
	p.selectPR(nil, pr11, true)
	tester.Frame()
	if !tester.HasText("公司 GitHub") || !tester.HasText("#10") || !tester.HasText("请补充边界单测") {
		t.Fatalf("confirm dialog must show frozen PR #10 account/repo/number/body, texts=%q", tester.Texts())
	}

	// 模拟提交失败：必须发往 #10 且完整保留 #10 的草稿
	mc.reviewErr = errors.New("HTTP 500 upstream error")
	if err := tester.Click(msg.PrConfirmSubmit()); err != nil {
		t.Fatalf("click confirm failed: %v", err)
	}
	if len(mc.submitted) != 1 || mc.submitted[0].Number != 10 || mc.submitted[0].Body != "请补充边界单测" {
		t.Fatalf("submission must target frozen PR #10 without cross-posting, got %+v", mc.submitted)
	}
	if p.DraftBodyFor(pr10.Key()) != "请补充边界单测" {
		t.Fatalf("failed submission must preserve draft, got %q", p.DraftBodyFor(pr10.Key()))
	}

	// 4. 「让 Agent 审查」保留原有草稿、填入参数、退出 PR 页且不自动发送
	a.OpenPluginRailPage(domain.RailPageID)
	det10 := mc.details[10]
	p.handoffPRToAgent(nil, msg, pr10, &det10, true)
	if a.ActivePluginRailPage != "" {
		t.Fatalf("expected leaving PR rail page, got %q", a.ActivePluginRailPage)
	}
	if !strings.Contains(a.Input, "原有用户草稿") || !strings.Contains(a.Input, "read_pull_request") || !a.PendingDraftSet {
		t.Fatalf("expected preserved draft + tool args, got input=%q set=%v", a.Input, a.PendingDraftSet)
	}

	// 5. 窄窗模式应展示返回按钮
	narrowTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(pal.Shell)
		p.BuildRailPage(c, pal, msg, domain.RailPageID, 520, 720)
	}, 520, 720)
	p.selectPR(nil, pr10, true)
	narrowTester.Frame()
	if !narrowTester.HasText(msg.PrBack()) {
		t.Fatalf("narrow detail view must render back button, texts=%q", narrowTester.Texts())
	}
}

func TestSettingsVerifyBeforeSaveZeroEchoAndEnvironmentSection(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{DataDir: dir}
	mc := &mockClient{
		verifyErr: errors.New("401 unauthorized"),
		identity:  forge.Identity{Username: "me", DisplayName: "Me"},
	}
	p := New(a)
	p.SetTestOverrides(func(forge.ClientOptions) (forge.Client, error) { return mc, nil }, nil, time.Now)
	if err := p.Activate(nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Deactivate(context.Background()) }()

	msg := locales.In("zh-Hans")
	pal := theme.Compute(false, ui.Hex("#339cff"), 0.5)

	// 1. 设置页添加账号：验证失败不得保存
	p.openAccountEditor(nil)
	p.uiMu.Lock()
	p.accountEditor.token = "ghp_secret_never_echo_999"
	p.accountEditor.label = "测试号"
	p.uiMu.Unlock()

	p.submitAccountEditor(nil, msg, p.accountEditor)
	if len(p.Service().Store().List()) != 0 {
		t.Fatal("settings editor must not save account when verification fails")
	}

	// 2. 验证成功后保存，且页面与再次编辑均零回显明文 PAT
	mc.mu.Lock()
	mc.verifyErr = nil
	mc.mu.Unlock()
	p.submitAccountEditor(nil, msg, p.accountEditor)
	list := p.Service().Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 saved account, got %d", len(list))
	}
	setTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(pal.Shell)
		p.BuildSettingsBody(c, pal, msg)
		p.BuildSettingsOverlays(c, pal, msg)
	}, 720, 560)
	setTester.Frame()
	if setTester.HasText("ghp_secret_never_echo_999") {
		t.Fatal("settings UI must never echo plaintext PAT")
	}
	if !setTester.HasText(msg.PrSettingsTokenSaved()) {
		t.Fatalf("settings UI should show encrypted token badge, texts=%q", setTester.Texts())
	}

	// 3. 环境卡片：创建真实临时 git 仓库设好 origin 和分支，验证命中「由我创建」PR 并点击直达选中
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-b", "feat/env-check")
	runGit("remote", "add", "origin", "https://github.com/acme/demo.git")

	mc.mu.Lock()
	mc.prs = []forge.PRSummary{{
		AccountID: list[0].ID, AccountLabel: "测试号", Platform: forge.PlatformGitHub, BaseURL: "https://github.com",
		RepoFullName: "acme/demo", Number: 77, Title: "Env match PR", Author: "me",
		HeadBranch: "feat/env-check", BaseBranch: "main",
		Groups: []forge.PRGroup{forge.GroupAuthored}, Checks: forge.CheckSuccess,
	}}
	mc.mu.Unlock()
	p.Service().RefreshAll(context.Background())

	secs := p.EnvironmentSections(stateplugins.EnvironmentSectionReq{CWD: repoDir}, msg)
	if len(secs) != 1 || !secs[0].HasContent {
		headInfo, headOK := domain.ReadRepoHeadInfo(context.Background(), repoDir)
		t.Fatalf("expected 1 matching environment PR section, got %+v (headOK=%v, headInfo=%+v, items=%d)",
			secs, headOK, headInfo, len(p.Service().Snapshot().Items))
	}
	envTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(pal.Shell)
		secs[0].Render(c, pal)
	}, 360, 80)
	envTester.Frame()
	if !envTester.HasText("#77 Env match PR") || !envTester.HasText(msg.PrEnvCheckSuccess()) {
		t.Fatalf("env section missing PR title or check status, texts=%q", envTester.Texts())
	}
	if err := envTester.Click("#77 Env match PR"); err != nil {
		t.Fatalf("click env PR row failed: %v", err)
	}
	if a.ActivePluginRailPage != domain.RailPageID {
		t.Fatalf("clicking env PR row must jump to PR rail page, got %q", a.ActivePluginRailPage)
	}
	p.uiMu.Lock()
	selKey := p.selectedKey
	p.uiMu.Unlock()
	if selKey != mc.prs[0].Key() {
		t.Fatalf("clicking env PR row must select %q, got %q", mc.prs[0].Key(), selKey)
	}
}
