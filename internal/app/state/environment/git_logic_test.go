// git_logic_test.go 全覆盖测试环境卡片 Git 快捷动作、下拉菜单、提醒显隐、默认分支确认、分支名清洗及性能基准。
package environment

import (
	"testing"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

func gitLogicIntPtr(n int) *int {
	return &n
}

func gitLogicDirtyChanges() []gitutil.FileChange {
	return []gitutil.FileChange{{Path: "main.go", Unstaged: true}}
}

func TestSanitizeNewBranchName(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "feat/env-card", want: "feat/env-card"},
		{raw: "  feat  new branch  ", want: "feat-new-branch"},
		{raw: "feat/new\t\nbranch", want: "feat/new-branch"},
		{raw: "  --feat..v2...1--  ", want: "feat.v2.1"},
		{raw: "/leading/and/trailing/", want: "leading/and/trailing"},
		{raw: "  /feat/中文 分支..1/ ", want: "feat/中文-分支.1"},
		{raw: "   ", want: ""},
		{raw: "---...///", want: ""},
		{raw: " . . ", want: ""},
		{raw: "@", want: ""},
		{raw: "bad.lock", want: ""},
		{raw: "feat//double-slash", want: ""},
		{raw: "bad:colon", want: ""},
		{raw: "bad~tilde", want: ""},
		{raw: "bad^caret", want: ""},
		{raw: "bad?question", want: ""},
		{raw: "bad*star", want: ""},
		{raw: "bad[bracket", want: ""},
		{raw: `bad\slash`, want: ""},
		{raw: "bad@{reflog}", want: ""},
	}

	for _, tc := range cases {
		if got := SanitizeNewBranchName(tc.raw); got != tc.want {
			t.Errorf("SanitizeNewBranchName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestHasWorkingChanges(t *testing.T) {
	if HasWorkingChanges(gitutil.Status{IsRepo: true}) {
		t.Fatal("空 Changes 不应判定为有工作区改动")
	}
	if !HasWorkingChanges(gitutil.Status{IsRepo: true, Changes: gitLogicDirtyChanges()}) {
		t.Fatal("存在 Changes 时应判定为有工作区改动")
	}
}

func TestResolveGitQuickActionAllRemoteStates(t *testing.T) {
	m := locales.In("zh-Hans")

	cases := []struct {
		name string
		st   gitutil.Status
		want GitQuickAction
	}{
		{
			name: "not a repo",
			st:   gitutil.Status{IsRepo: false},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.GitNoRepoTitle()},
		},
		{
			name: "in-progress clean",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteInProgress, Operation: "rebase"},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.GitSyncFinishFirst()},
		},
		{
			name: "in-progress dirty",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteInProgress, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.GitSyncFinishFirst()},
		},
		{
			name: "detached clean with Inspect short sha branch",
			st:   gitutil.Status{IsRepo: true, Branch: "@a1b2c3d", Head: "a1b2c3d", RemoteState: gitutil.RemoteDetached},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.EnvGitDetachedNotice()},
		},
		{
			name: "detached dirty allows local commit",
			st:   gitutil.Status{IsRepo: true, Branch: "@a1b2c3d", Head: "a1b2c3d", RemoteState: gitutil.RemoteDetached, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Action: GitActionCommit, Tip: m.GitCommit()},
		},
		{
			name: "empty branch name treated as detached",
			st:   gitutil.Status{IsRepo: true, Branch: "", RemoteState: gitutil.RemoteTracking},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.EnvGitDetachedNotice()},
		},
		{
			name: "no-commits clean",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNoCommits},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.GitSyncNoCommits()},
		},
		{
			name: "no-commits dirty commits locally",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNoCommits, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Action: GitActionCommit, Tip: m.GitCommit()},
		},
		{
			name: "no-remote clean",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNone},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.EnvGitCleanReason()},
		},
		{
			name: "no-remote dirty commits locally",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNone, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Action: GitActionCommit, Tip: m.GitCommit()},
		},
		{
			name: "no-upstream multiple remotes clean",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: ""},
			want: GitQuickAction{Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, Tip: m.GitSyncManyRemotes()},
		},
		{
			name: "no-upstream multiple remotes dirty commits locally",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: "", Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Action: GitActionCommit, Tip: m.GitCommit()},
		},
		{
			name: "no-upstream single remote never published clean",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Unpushed: nil},
			want: GitQuickAction{Label: m.GitPublishBranch(), Icon: GitIconUpload, Action: GitActionPublish, Tip: m.GitSyncPublishTo("origin")},
		},
		{
			name: "no-upstream single remote dirty commit_push",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.EnvGitCommitAndPush(), Icon: GitIconUpload, Action: GitActionCommitPush, Tip: m.EnvGitCommitAndPush()},
		},
		{
			name: "no-upstream single remote with unpushed commits",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Unpushed: gitLogicIntPtr(2)},
			want: GitQuickAction{Label: m.GitPush(), Icon: GitIconUpload, Action: GitActionPush, Tip: m.GitSyncPushTo("origin", "feat/a")},
		},
		{
			name: "no-upstream single remote zero unpushed commits",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/a", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Unpushed: gitLogicIntPtr(0)},
			want: GitQuickAction{Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, Tip: m.EnvGitNoLocalCommits()},
		},
		{
			name: "tracking clean up to date",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, Tip: m.EnvGitUpToDateReason()},
		},
		{
			name: "tracking ahead",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Ahead: 3},
			want: GitQuickAction{Label: m.GitPush(), Icon: GitIconUpload, Action: GitActionPush, Tip: m.GitSyncPushToUpstream("origin/main")},
		},
		{
			name: "tracking behind",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Behind: 2},
			want: GitQuickAction{Label: m.GitPull(), Icon: GitIconDownload, Action: GitActionPull, Tip: m.GitSyncPullFf(2)},
		},
		{
			name: "tracking diverged",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Ahead: 1, Behind: 2},
			want: GitQuickAction{Label: m.EnvGitSyncBranch(), Icon: GitIconInfo, Disabled: true, Tip: m.EnvGitDivergedReason()},
		},
		{
			name: "tracking dirty up to date commit_push",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.EnvGitCommitAndPush(), Icon: GitIconUpload, Action: GitActionCommitPush, Tip: m.EnvGitCommitAndPush()},
		},
		{
			name: "tracking dirty behind commits locally only",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Behind: 1, Changes: gitLogicDirtyChanges()},
			want: GitQuickAction{Label: m.GitCommit(), Icon: GitIconCommit, Action: GitActionCommit, Tip: m.GitCommit()},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveGitQuickAction(tc.st, m)
			if got != tc.want {
				t.Fatalf("ResolveGitQuickAction = %+v,\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestBuildGitMenuItems(t *testing.T) {
	m := locales.In("zh-Hans")

	if items := BuildGitMenuItems(gitutil.Status{IsRepo: false}, false, m); len(items) != 0 {
		t.Fatalf("非仓库应返回空菜单，实际 %+v", items)
	}

	cases := []struct {
		name string
		st   gitutil.Status
		busy bool
		want []GitMenuItem
	}{
		{
			name: "no-remote clean has commit only",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNone},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitCleanReason(), Action: GitActionCommit},
			},
		},
		{
			name: "no-commits dirty has commit only enabled",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNoCommits, Changes: gitLogicDirtyChanges()},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: false, Action: GitActionCommit},
			},
		},
		{
			name: "detached dirty commit enabled push disabled with detached reason",
			st:   gitutil.Status{IsRepo: true, Branch: "@1234567", RemoteState: gitutil.RemoteDetached, Changes: gitLogicDirtyChanges()},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: false, Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.EnvGitDetachedNotice(), Action: GitActionPush},
			},
		},
		{
			name: "in-progress disables commit and push with finish-first",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteInProgress, Changes: gitLogicDirtyChanges()},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.GitSyncFinishFirst(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.GitSyncFinishFirst(), Action: GitActionPush},
			},
		},
		{
			name: "no-upstream never published enables publish",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/x", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Unpushed: nil},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitCleanReason(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPublishBranch(), Icon: GitIconUpload, Disabled: false, Action: GitActionPublish},
			},
		},
		{
			name: "no-upstream multiple remotes disables push with many-remotes",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/x", RemoteState: gitutil.RemoteNoUpstream, Remote: ""},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitCleanReason(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.GitSyncManyRemotes(), Action: GitActionPush},
			},
		},
		{
			name: "no-upstream zero unpushed disables push with no-local-commits",
			st:   gitutil.Status{IsRepo: true, Branch: "feat/x", RemoteState: gitutil.RemoteNoUpstream, Remote: "origin", Unpushed: gitLogicIntPtr(0)},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitCleanReason(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.EnvGitNoLocalCommits(), Action: GitActionPush},
			},
		},
		{
			name: "tracking behind disables push with behind reason and keeps pull enabled",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Ahead: 1, Behind: 2},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitCleanReason(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.EnvGitBehindNotice(), Action: GitActionPush},
				{ID: "pull", Label: m.GitPull(), Icon: GitIconDownload, Disabled: false, Action: GitActionPull},
			},
		},
		{
			name: "tracking dirty ahead all three enabled",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Ahead: 2, Changes: gitLogicDirtyChanges()},
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: false, Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: false, Action: GitActionPush},
				{ID: "pull", Label: m.GitPull(), Icon: GitIconDownload, Disabled: false, Action: GitActionPull},
			},
		},
		{
			name: "busy disables all tracking items with action-in-progress",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Ahead: 2, Changes: gitLogicDirtyChanges()},
			busy: true,
			want: []GitMenuItem{
				{ID: "commit", Label: m.GitCommit(), Icon: GitIconCommit, Disabled: true, DisabledReason: m.EnvGitActionInProgress(), Action: GitActionCommit},
				{ID: "push", Label: m.GitPush(), Icon: GitIconUpload, Disabled: true, DisabledReason: m.EnvGitActionInProgress(), Action: GitActionPush},
				{ID: "pull", Label: m.GitPull(), Icon: GitIconDownload, Disabled: true, DisabledReason: m.EnvGitActionInProgress(), Action: GitActionPull},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildGitMenuItems(tc.st, tc.busy, m)
			if len(got) != len(tc.want) {
				t.Fatalf("菜单项数量 = %d, want %d\ngot:  %+v\nwant: %+v", len(got), len(tc.want), got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("items[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestHasGitMenuContent(t *testing.T) {
	m := locales.In("zh-Hans")

	cases := []struct {
		name string
		st   gitutil.Status
		busy bool
		want bool
	}{
		{
			name: "not a repo",
			st:   gitutil.Status{IsRepo: false},
			want: false,
		},
		{
			name: "clean no-remote has no usable item or notice",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteNone},
			want: false,
		},
		{
			name: "clean detached has detached notice even when busy",
			st:   gitutil.Status{IsRepo: true, Branch: "@abc", RemoteState: gitutil.RemoteDetached},
			busy: true,
			want: true,
		},
		{
			name: "in-progress has notice even when busy",
			st:   gitutil.Status{IsRepo: true, Branch: "main", RemoteState: gitutil.RemoteInProgress},
			busy: true,
			want: true,
		},
		{
			name: "clean behind with ahead=0 shows behind notice even when busy",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", RemoteState: gitutil.RemoteTracking, Behind: 3},
			busy: true,
			want: true,
		},
		{
			name: "clean synced tracking busy hides empty menu",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", RemoteState: gitutil.RemoteTracking},
			busy: true,
			want: false,
		},
		{
			name: "clean synced tracking idle has enabled pull",
			st:   gitutil.Status{IsRepo: true, Branch: "main", Upstream: "origin/main", RemoteState: gitutil.RemoteTracking},
			busy: false,
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := BuildGitMenuItems(tc.st, tc.busy, m)
			if got := HasGitMenuContent(tc.st, items); got != tc.want {
				t.Fatalf("HasGitMenuContent = %v, want %v (items=%+v)", got, tc.want, items)
			}
		})
	}
}

func TestRequiresGitActionConfirm(t *testing.T) {
	cases := []struct {
		action GitActionKind
		want   bool
	}{
		{GitActionCommit, true},
		{GitActionCommitPush, true},
		{GitActionPush, true},
		{GitActionPublish, true},
		{GitActionPull, true},
		{"", false},
		{"unknown", false},
	}

	for _, tc := range cases {
		if got := RequiresGitActionConfirm(tc.action); got != tc.want {
			t.Errorf("RequiresGitActionConfirm(%q) = %v, want %v", tc.action, got, tc.want)
		}
	}
}

func TestRequiresDefaultBranchConfirm(t *testing.T) {
	cases := []struct {
		action          GitActionKind
		isDefaultBranch bool
		want            bool
	}{
		{GitActionCommitPush, true, true},
		{GitActionPush, true, true},
		{GitActionPublish, true, true},
		{GitActionCommit, true, false},
		{GitActionPull, true, false},
		{"", true, false},
		{GitActionCommitPush, false, false},
		{GitActionPush, false, false},
		{GitActionPublish, false, false},
		{GitActionCommit, false, false},
		{GitActionPull, false, false},
	}

	for _, tc := range cases {
		if got := RequiresDefaultBranchConfirm(tc.action, tc.isDefaultBranch); got != tc.want {
			t.Errorf("RequiresDefaultBranchConfirm(%q, %v) = %v, want %v", tc.action, tc.isDefaultBranch, got, tc.want)
		}
	}
}

func TestResolveGitActionConfirmCopy(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			m := locales.In(locale)
			cases := []struct {
				name    string
				confirm PendingGitActionConfirm
				want    GitActionConfirmCopy
			}{
				{
					name:    "default branch commit_push",
					confirm: PendingGitActionConfirm{Action: GitActionCommitPush, Branch: "main", IsDefaultBranch: true},
					want: GitActionConfirmCopy{
						Title:                  m.EnvGitDefaultBranchTitle(),
						Detail:                 m.EnvGitDefaultBranchCommitPushBody("main"),
						ConfirmLabel:           m.EnvGitDefaultBranchConfirm(),
						IsDefaultBranchWarning: true,
					},
				},
				{
					name:    "default branch push",
					confirm: PendingGitActionConfirm{Action: GitActionPush, Branch: "main", IsDefaultBranch: true},
					want: GitActionConfirmCopy{
						Title:                  m.EnvGitDefaultBranchTitle(),
						Detail:                 m.EnvGitDefaultBranchPushBody("main"),
						ConfirmLabel:           m.EnvGitDefaultBranchConfirm(),
						IsDefaultBranchWarning: true,
					},
				},
				{
					name:    "default branch publish",
					confirm: PendingGitActionConfirm{Action: GitActionPublish, Branch: "main", IsDefaultBranch: true},
					want: GitActionConfirmCopy{
						Title:                  m.EnvGitDefaultBranchTitle(),
						Detail:                 m.EnvGitDefaultBranchPushBody("main"),
						ConfirmLabel:           m.EnvGitDefaultBranchConfirm(),
						IsDefaultBranchWarning: true,
					},
				},
				{
					name:    "feature branch commit_push",
					confirm: PendingGitActionConfirm{Action: GitActionCommitPush, Branch: "dev"},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmCommitPushTitle(),
						Detail:       m.EnvGitConfirmCommitPushBody("dev"),
						ConfirmLabel: m.EnvGitConfirmCommitPushOk(),
					},
				},
				{
					name:    "branch commit",
					confirm: PendingGitActionConfirm{Action: GitActionCommit, Branch: "main", IsDefaultBranch: true},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmCommitTitle(),
						Detail:       m.EnvGitConfirmCommitBody("main"),
						ConfirmLabel: m.EnvGitConfirmCommitOk(),
					},
				},
				{
					name:    "detached commit",
					confirm: PendingGitActionConfirm{Action: GitActionCommit},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmCommitTitle(),
						Detail:       m.EnvGitConfirmCommitDetachedBody(),
						ConfirmLabel: m.EnvGitConfirmCommitOk(),
					},
				},
				{
					name:    "feature branch push",
					confirm: PendingGitActionConfirm{Action: GitActionPush, Branch: "feat/a"},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmPushTitle(),
						Detail:       m.EnvGitConfirmPushBody("feat/a"),
						ConfirmLabel: m.EnvGitConfirmPushOk(),
					},
				},
				{
					name:    "feature branch publish",
					confirm: PendingGitActionConfirm{Action: GitActionPublish, Branch: "feat/new"},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmPublishTitle(),
						Detail:       m.EnvGitConfirmPublishBody("feat/new"),
						ConfirmLabel: m.EnvGitConfirmPublishOk(),
					},
				},
				{
					name:    "pull on default branch",
					confirm: PendingGitActionConfirm{Action: GitActionPull, Branch: "main", IsDefaultBranch: true},
					want: GitActionConfirmCopy{
						Title:        m.EnvGitConfirmPullTitle(),
						Detail:       m.EnvGitConfirmPullBody("main"),
						ConfirmLabel: m.EnvGitConfirmPullOk(),
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if got := ResolveGitActionConfirmCopy(tc.confirm, m); got != tc.want {
						t.Fatalf("ResolveGitActionConfirmCopy(%+v) = %+v, want %+v", tc.confirm, got, tc.want)
					}
				})
			}
		})
	}
}

var (
	benchQuickSink GitQuickAction
	benchItemsSink []GitMenuItem
)

func BenchmarkGitEnvLogic(b *testing.B) {
	m := locales.In("zh-Hans")
	states := []gitutil.Status{
		{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Changes: gitLogicDirtyChanges()},
		{IsRepo: true, Branch: "main", Upstream: "origin/main", Remote: "origin", RemoteState: gitutil.RemoteTracking, Behind: 2},
		{IsRepo: true, Branch: "feat/env", Remote: "origin", RemoteState: gitutil.RemoteNoUpstream, Unpushed: nil},
		{IsRepo: true, Branch: "@a1b2c3d", RemoteState: gitutil.RemoteDetached},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := states[i&3]
		qa := ResolveGitQuickAction(st, m)
		items := BuildGitMenuItems(st, false, m)
		if qa.Label == "" || len(items) == 0 {
			b.Fatalf("基准产出异常：qa=%+v items=%+v", qa, items)
		}
		benchQuickSink = qa
		benchItemsSink = items
	}
}
