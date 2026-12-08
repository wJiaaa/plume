package pullrequests

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/tokens/theme"
)

func maybeWritePRShot(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	outDir := strings.TrimSpace(os.Getenv("PLUME_PR_SHOTS"))
	if outDir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(outDir, name+".png"), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestPRVisualRenderParity(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	a := &state.App{DataDir: dir}
	mc := &mockClient{
		identity: forge.Identity{Username: "reviewer", DisplayName: "Reviewer"},
	}
	p := New(a, nil)
	p.SetTestOverrides(func(forge.ClientOptions) (forge.Client, error) { return mc, nil }, nil, func() time.Time { return now })
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	defer func() { _ = p.Deactivate(context.Background()) }()

	acct, err := p.Service().VerifyAndSaveAccount(context.Background(), domain.AccountDraft{
		Platform: forge.PlatformGitLab, BaseURL: "https://gitlab.example.com", Token: "glpat_test", Label: "公司 GitLab",
	})
	if err != nil {
		t.Fatal(err)
	}

	pr1 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitLab", Platform: forge.PlatformGitLab, BaseURL: "https://gitlab.example.com",
		RepoFullName: "lock/lokra", Number: 3993, Title: "feat(commerce):提供修改商城会员积分接口-南讯",
		State: "open", Author: "huangjunwen", HeadBranch: "feat/hjw-97659", BaseBranch: "dev",
		WebURL:    "https://gitlab.example.com/lock/lokra/-/merge_requests/3993",
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-25 * time.Minute),
		Groups: []forge.PRGroup{forge.GroupWaitingReview}, Checks: forge.CheckFailure,
		Labels: []string{"commerce", "api"}, Additions: 2114, Deletions: 69, ChangedFiles: 44, CommentCount: 2,
	}
	pr2 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitLab", Platform: forge.PlatformGitLab, BaseURL: "https://gitlab.example.com",
		RepoFullName: "EPG/common/openapi-bridge", Number: 412, Title: "refactor: 统一上报入口并简化单地址客户端",
		State: "open", Author: "reviewer", HeadBranch: "feat/master-echat", BaseBranch: "main",
		WebURL:    "https://gitlab.example.com/EPG/common/openapi-bridge/-/merge_requests/412",
		CreatedAt: now.Add(-5 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour),
		Groups: []forge.PRGroup{forge.GroupAuthored}, Checks: forge.CheckSuccess,
		ReviewState: "APPROVED", Additions: 128, Deletions: 84, ChangedFiles: 7,
	}
	pr3 := forge.PRSummary{
		AccountID: acct.ID, AccountLabel: "公司 GitLab", Platform: forge.PlatformGitLab, BaseURL: "https://gitlab.example.com",
		RepoFullName: "EPG/contact", Number: 107, Title: "feat(contact): 新增 Mac 搜索好友调用链",
		State: "open", Draft: true, Author: "lin", HeadBranch: "feat/master-8.0.80-finder", BaseBranch: "main",
		WebURL:    "https://gitlab.example.com/EPG/contact/-/merge_requests/107",
		CreatedAt: now.Add(-30 * time.Hour), UpdatedAt: now.Add(-26 * time.Hour),
		Groups: []forge.PRGroup{forge.GroupReviewed}, Checks: forge.CheckPending,
		Additions: 412, Deletions: 15, ChangedFiles: 12,
	}
	mc.prs = []forge.PRSummary{pr1, pr2, pr3}
	mc.details = map[int]forge.PRDetail{
		3993: {
			Summary: pr1,
			Body:    "- [云舟任务: #商城##南讯##API开发#提供修改商城会员积分接口](https://flows.example.com/tasks/97659)\n- 手机号接口已调试完成\n- 补充了 `commerce_mall_provider_config` 建表 SQL",
			Checks: []forge.CheckItem{
				{Name: "Pipeline · failed", Status: "failed", Conclusion: forge.CheckFailure, URL: "https://gitlab.example.com/lock/lokra/-/pipelines/41"},
				{Name: "lint-sql", Status: "success", Conclusion: forge.CheckSuccess, URL: "https://gitlab.example.com/lock/lokra/-/jobs/42"},
			},
			Reviewers: []forge.PRReviewer{
				{Login: "alice", State: "APPROVED"},
				{Login: "reviewer", State: "REQUESTED"},
			},
			Commits: []forge.PRCommit{
				{SHA: "b3201ea", Headline: "feat(commerce): 提供修改商城会员积分接口-南讯", Author: "huangjunwen", CreatedAt: now.Add(-90 * time.Minute)},
			},
			Comments: []forge.PRComment{
				{ID: "1", Author: "alice", Body: "请确认 `nanxun_app_secret_cipher` 字段长度是否足够容纳国密密文。", CreatedAt: now.Add(-40 * time.Minute), Kind: "comment", ReviewState: "APPROVED"},
				{ID: "2", Author: "huangjunwen", Body: "已核对，最大密文 512 字节，`VARCHAR(1024)` 留足余量。", CreatedAt: now.Add(-15 * time.Minute), Kind: "comment"},
			},
			Diff: forge.PRDiff{
				TotalFiles: 2,
				Files: []forge.DiffFile{
					{
						Path: "lokra-commerce/sql/init/commerce_init.sql", Status: 'M', Added: 5, Removed: 0,
						Patch: "@@ -20,6 +20,11 @@ CREATE TABLE IF NOT EXISTS `commerce_mall_provider_config`\n+  `nanxun_app_id`            VARCHAR(128)  NOT NULL DEFAULT '' COMMENT '南讯appId',\n+  `nanxun_app_secret_cipher` VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '南讯appSecret密文',\n",
					},
					{
						Path: "lokra-commerce/internal/points/service.go", Status: 'A', Added: 42, Removed: 0,
						Patch: "@@ -0,0 +1,4 @@\n+package points\n+\n+func UpdateMemberPoints() error { return nil }\n",
					},
				},
			},
		},
		412: {Summary: pr2, Body: "统一上报入口。"},
		107: {Summary: pr3, Body: "草稿 PR。"},
	}
	p.Service().RefreshAll(context.Background())

	msg := locales.In("zh-Hans")
	type viewCfg struct {
		dark, showSidebar bool
		w, h              float32
	}
	cfgSig := ui.NewSignal(viewCfg{dark: false, showSidebar: true, w: 1200, h: 780})
	tester := ui.NewTester(func() {
		ui.DynamicOn(cfgSig.Get, func(cfg viewCfg) {
			pal := theme.Compute(cfg.dark, theme.AccentBlue, 0.5)
			ui.Current().Root().Style(s.Background(pal.WindowBg))
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				sideW := float32(0)
				if cfg.showSidebar {
					sideW = 248
					ui.Column().Style(s.Width(sideW), s.NoShrink(true), s.Height(s.Fill), s.Background(pal.WindowBg)).Children(func() {
						p.BuildRailPageSidebar(pal, msg, stateplugins.PageSidebarReq{
							PageID: domain.RailPageID, Width: sideW, StickyBg: pal.WindowBg,
						})
					})
				}
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
					p.BuildRailPage(pal, msg, domain.RailPageID, cfg.w-sideW, cfg.h)
				})
			})
		})
	}, 1200, 780)

	stepFrames := func(n int) {
		for range n {
			tester.Advance(16 * time.Millisecond)
			tester.Frame()
		}
	}

	// 1. 浅色宽屏摘要：验证左自定义侧栏 + 右纯平详情主舞台，且 Markdown 链接已真正渲染（无原始 URL 语法裸露）
	stepFrames(6)
	lightImg := tester.Image()
	maybeWritePRShot(t, "01-light-summary", lightImg)
	if !tester.HasText(msg.PrGroupWaitingReview()) || !tester.HasText(msg.PrGroupAuthored()) {
		t.Fatalf("左侧自定义主侧栏应渲染 PR 分组标题，texts=%q", tester.Texts())
	}
	if tester.HasText("](https://flows.example.com/tasks/97659)") {
		t.Fatalf("PR 描述 Markdown 不得原样输出未渲染链接语法，texts=%q", tester.Texts())
	}
	if !tester.HasText("1 项失败 · 共 2 项") || !tester.HasText("Pipeline · failed") {
		t.Fatalf("摘要页缺少检查汇总或自动展开的失败检查项，texts=%q", tester.Texts())
	}

	// 2. 深色宽屏摘要
	cfgSig.Set(viewCfg{dark: true, showSidebar: true, w: 1200, h: 780})
	tester.SetDark(true)
	stepFrames(6)
	darkImg := tester.Image()
	maybeWritePRShot(t, "02-dark-summary", darkImg)
	if px := darkImg.RGBAAt(600, 12); px.R > 60 || px.G > 60 || px.B > 60 {
		t.Fatalf("深色详情背景应为深色，got=%+v", px)
	}

	// 3. 浅色展开活动区（并展开首条评论查看 Markdown 渲染）
	cfgSig.Set(viewCfg{dark: false, showSidebar: true, w: 1200, h: 780})
	tester.SetDark(false)
	stepFrames(2)
	if err := tester.Click(msg.PrSectionActivity()); err != nil {
		t.Fatalf("click activity failed: %v", err)
	}
	stepFrames(20)
	p.activityItemExp["c-1"] = true
	p.bumpPage()
	stepFrames(16)
	maybeWritePRShot(t, "03-light-activity-open", tester.Image())
	if !tester.HasText("b3201ea") || !tester.HasText("nanxun_app_secret_cipher") {
		t.Fatalf("活动区应展示提交哈希与展开后的评论正文，texts=%q", tester.Texts())
	}

	// 4. 浅色「代码」Tab
	if err := tester.Click(msg.PrTabCode()); err != nil {
		t.Fatalf("click code tab failed: %v", err)
	}
	stepFrames(8)
	maybeWritePRShot(t, "04-light-code-tab", tester.Image())
	if !tester.HasText("commerce_init.sql") || !tester.HasText("service.go") {
		t.Fatalf("代码 Tab 应渲染文件变更列表，texts=%q", tester.Texts())
	}

	// 5. 窄屏主舞台模式（520px，隐藏常驻侧栏由宿主抽屉承载列表）
	p.detailTab = "summary"
	cfgSig.Set(viewCfg{dark: false, showSidebar: false, w: 520, h: 760})
	tester.Resize(520, 760)
	p.bumpPage()
	stepFrames(8)
	maybeWritePRShot(t, "05-narrow-detail", tester.Image())
	if !tester.HasText("feat(commerce):提供修改商城会员积分接口-南讯") || tester.HasText(msg.PrSearchPlaceholder()) {
		t.Fatalf("窄屏主舞台应全宽展示 PR 详情且不自绘二级列表栏，texts=%q", tester.Texts())
	}
	assertCleanPRSignals(t, tester)
}
