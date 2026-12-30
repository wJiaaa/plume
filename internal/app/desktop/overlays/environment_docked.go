// environment_docked.go 负责宽屏停靠态与窄屏悬浮态环境卡片的五段细粒度依赖键与实时分区渲染。
package overlays

import (
	"strings"

	"github.com/egoist/mygo/ui"

	envreg "plume/internal/app/desktop/overlays/environment"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
)

func makeDockedEnvBand[K comparable](
	readSess func() (string, *state.SessionView),
	sessionCWD func(string) string,
	keyFn func(sid, cwd string, sv *state.SessionView) K,
	buildAll func(sid string, sv *state.SessionView) (envview.Prefs, []envview.SectionSnapshot),
	filterFn func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot,
	trackSession bool,
) envview.CardBandSource {
	var lastKey K
	var lastSID string
	var lastRev uint64
	var lastHasSess bool
	var lastVis bool
	var hasInit bool
	var cached []envview.SectionSnapshot
	return envview.CardBandSource{
		Key: func() envview.CardBandKey {
			sid, sv := readSess()
			cwd := sessionCWD(sid)
			key := keyFn(sid, cwd, sv)
			hasSess := sid != "" && sv != nil
			bandSID := ""
			if trackSession {
				bandSID = sid
			}
			if !hasInit || key != lastKey || bandSID != lastSID || hasSess != lastHasSess {
				hasInit, lastKey, lastSID, lastHasSess = true, key, bandSID, hasSess
				lastRev++
				cached = ui.Untrack(func() []envview.SectionSnapshot {
					if !hasSess {
						return nil
					}
					prefs, secs := buildAll(sid, sv)
					return filterFn(prefs, secs)
				})
				lastVis = len(cached) > 0
			}
			if !lastVis {
				return envview.CardBandKey{Sig: 0, HasVisible: false, SessionID: bandSID}
			}
			return envview.CardBandKey{Sig: lastRev, HasVisible: true, SessionID: bandSID}
		},
		Build: func() []envview.SectionSnapshot {
			return cached
		},
	}
}

func (a *view) buildDockedEnvironmentCardLive(cp *pane.ChatPane, envState *envview.State, envRt *envview.RuntimeState) {
	c := ui.Current()
	readSess := func() (string, *state.SessionView) {
		if cp != nil {
			if cp.SessionID != "" {
				return cp.SessionID, a.app.ViewForPane(cp)
			}
			if !cp.IsPrimary() || a.app.Composer.Panes.IsSplit() {
				return "", nil
			}
		}
		return a.app.CurrentID, a.app.CurrentView()
	}
	buildAllSections := func(sid string, sv *state.SessionView) (envview.Prefs, []envview.SectionSnapshot) {
		loc := ui.Untrack(c.Locale)
		m := locales.In(loc)
		host := a.environmentHostFor(m, sid, sv, envState, envRt, true)
		host.Mode = envview.ModeDocked
		ctx := a.environmentProviderCtx(loc, m, host, envState, envRt, true)
		reg := a.ensureEnvRegistry()
		secs := mergeEnvironmentSections(reg.BuildSections(ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
		return a.app.Prefs.EnvironmentCardPrefs(), secs
	}
	envview.BuildCardLive(envState, envview.CardLiveSpec{
		Context: func() envview.ContextHost {
			// 订阅会话、项目与主舞台导航信号，确保宽屏切会话或目录变更时 SessionID/CWD 实时更新不冻结。
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			_ = a.app.WatchStageNav()
			sid, _ := readSess()
			return envview.ContextHost{
				SessionID: sid,
				CWD:       a.app.SessionCWD(sid),
				Reduced:   a.app.ReduceMotion(),
				Prefs: func() envview.Prefs {
					return a.app.Prefs.EnvironmentCardPrefs()
				},
				OnSavePrefs:     a.saveEnvironmentCardPrefs,
				Mode:            envview.ModeDocked,
				HasOpenSubMenu:  func() bool { return envRt.ScriptsMenuOpen || envRt.PluginsMenuOpen },
				OnCloseSubMenus: func() { envRt.CloseMenus() },
			}
		},
		MaxAvailHeight: func() float32 {
			_ = a.app.WatchPanelGeomRev()
			_ = a.app.WatchStageNav()
			_ = envState.Version()
			sh := float32(0)
			if cp != nil {
				sh = max(cp.EnsureStageH().Get(), cp.StageH, cp.PaneRect.H)
			} else if primary := a.app.PrimaryPane(); primary != nil {
				sh = max(primary.EnsureStageH().Get(), primary.StageH)
			}
			if sh <= 0 {
				sh = a.app.ChatSplit.StageH()
			}
			if sh <= 0 {
				return 0
			}
			avail := sh - 24
			if envState.IsRightPlanDocked() && envState.RightPlanHeight > 0 {
				avail = max(float32(180), avail-envState.RightPlanHeight-12)
			}
			return max(float32(140), avail)
		},
		Quick: makeDockedEnvBand(readSess, a.app.SessionCWD, func(_, cwd string, _ *state.SessionView) envQuickKey {
			return a.readEnvQuickKey(cwd)
		}, buildAllSections, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			var out []envview.SectionSnapshot
			for _, sec := range envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceHead) {
				if sec.Order < 0 {
					out = append(out, sec)
				}
			}
			return out
		}, false),
		Head: makeDockedEnvBand(readSess, a.app.SessionCWD, func(sid, cwd string, _ *state.SessionView) envHeadKey {
			return a.readEnvHeadKey(sid, cwd, envRt)
		}, buildAllSections, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			var out []envview.SectionSnapshot
			for _, sec := range envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceHead) {
				if sec.Order >= 0 {
					out = append(out, sec)
				}
			}
			return out
		}, false),
		VCS: makeDockedEnvBand(readSess, a.app.SessionCWD, func(sid, cwd string, _ *state.SessionView) envVCSKey {
			return a.readEnvVCSKey(sid, cwd, envState)
		}, buildAllSections, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			return envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceVCS)
		}, false),
		Body: makeDockedEnvBand(readSess, a.app.SessionCWD, func(sid, _ string, sv *state.SessionView) envBodyKey {
			return a.readEnvBodyKey(sid, sv, envState, envRt)
		}, buildAllSections, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			bg := envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceBackground)
			out := envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceOutput)
			return append(bg, out...)
		}, true),
		Foot: makeDockedEnvBand(readSess, a.app.SessionCWD, func(_, _ string, sv *state.SessionView) envFootKey {
			return a.readEnvFootKey(sv)
		}, buildAllSections, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			return envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceFoot)
		}, true),
	})
}

type envQuickKey struct {
	cwd           string
	locale        string
	hidden        bool
	gitRev        uint64
	pluginSnapVer uint64
	pluginsDomain uint64
}

func (a *view) readEnvQuickKey(cwd string) envQuickKey {
	sb := a.app.SidebarSignals()
	_, _ = sb.WatchSessions(), sb.WatchProjects()
	_ = a.app.WatchStageNav()
	pluginsDom := a.app.PluginsSignals().WatchCatalog()
	var plugVer uint64
	if a.host.PluginSnapshotVersion != nil {
		plugVer = a.host.PluginSnapshotVersion()
	}
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	return envQuickKey{
		cwd:           cwd,
		locale:        ui.Current().Locale(),
		hidden:        prefs.IsHidden(envreg.SectionQuickPanels),
		gitRev:        a.app.GitStatusRevFor(cwd),
		pluginSnapVer: plugVer,
		pluginsDomain: pluginsDom,
	}
}

type envHeadKey struct {
	cwd             string
	projID          string
	locale          string
	preferredEditor string
	editorsRev      uint64
	openInHidden    bool
	scriptsHidden   bool
	knowledgeHidden bool
	scriptsRev      uint64
	runningRev      uint64
	repoScriptsRev  uint64
	busyScriptID    string
	runJobID        string
	runPort         int
	runURL          string
}

func (a *view) readEnvHeadKey(sid, cwd string, envRt *envview.RuntimeState) envHeadKey {
	sb := a.app.SidebarSignals()
	_, _ = sb.WatchSessions(), sb.WatchProjects()
	_ = a.app.WatchStageNav()
	busyScriptID := ""
	if envRt != nil {
		_ = envRt.Version()
		busyScriptID = envRt.BusyScriptID
	}
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	projID := ""
	if proj := a.app.ProjectForSession(sid); proj != nil {
		projID = proj.ID
	}
	var runJobID, runURL string
	var runPort int
	if a.app.AgentRuntime.RunningScripts != nil && sid != "" {
		if rs := a.app.AgentRuntime.RunningScripts[sid]; rs != nil {
			runJobID = rs.JobID
			runPort = rs.Port
			runURL = rs.URL
		}
	}
	return envHeadKey{
		cwd:             cwd,
		projID:          projID,
		locale:          ui.Current().Locale(),
		preferredEditor: strings.TrimSpace(a.app.Prefs.PreferredEditor()),
		editorsRev:      a.app.EditorsRev(),
		openInHidden:    prefs.IsHidden(envview.SectionOpenIn),
		scriptsHidden:   prefs.IsHidden(envreg.SectionScripts),
		knowledgeHidden: prefs.IsHidden(envreg.SectionKnowledge),
		scriptsRev:      a.app.ScriptsRev(),
		runningRev:      a.app.RunningScriptsRev(),
		repoScriptsRev:  a.host.RepoScriptsCache().Rev(),
		busyScriptID:    busyScriptID,
		runJobID:        runJobID,
		runPort:         runPort,
		runURL:          runURL,
	}
}

type envVCSKey struct {
	cwd              string
	hasProject       bool
	locale           string
	gitBranchHidden  bool
	gitActionsHidden bool
	gitRev           uint64
	branchSwitching  bool
	gitInit          bool
	gitSwitching     bool
	gitCommitting    bool
	gitProgress      string
	gitSuccess       string
}

// readEnvVCSKey 仅订阅目录、项目归属与 Git 仓库细粒度信号，剔除会话 ID 与消息流噪声，
// 确保同项目切会话命中 WorkspaceCache 时 VCS 分区零重建、零闪烁。
func (a *view) readEnvVCSKey(sid, cwd string, envState *envview.State) envVCSKey {
	sb := a.app.SidebarSignals()
	_, _ = sb.WatchSessions(), sb.WatchProjects()
	_ = a.app.WatchStageNav()
	var gw envview.GitWorkState
	if envState != nil {
		_ = envState.Version()
		gw = envState.GitWork
	}
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	return envVCSKey{
		cwd:              cwd,
		hasProject:       a.app.ProjectForSession(sid) != nil,
		locale:           ui.Current().Locale(),
		gitBranchHidden:  prefs.IsHidden(envview.SectionGitBranch),
		gitActionsHidden: prefs.IsHidden(envview.SectionGitActions),
		gitRev:           a.app.GitStatusRevFor(cwd),
		branchSwitching:  a.app.WatchBranchSwitching(),
		gitInit:          gw.Initializing,
		gitSwitching:     gw.Switching,
		gitCommitting:    gw.Committing,
		gitProgress:      gw.ProgressLabel,
		gitSuccess:       gw.InlineSuccess,
	}
}

type envBodyKey struct {
	locale        string
	hiddenKey     string
	allRefs       bool
	busyJobID     string
	busyWakeupID  string
	refsRev       uint64
	plansRev      uint64
	bgJobsRev     uint64
	endpointsRev  uint64
	subSessHash   uint64
	pluginSnapVer uint64
	pluginsDomain uint64
}

func (a *view) envChildSessionsDigest(sid string) uint64 {
	if sid == "" {
		return 0
	}
	h := uint64(14695981039346656037)
	for _, s := range a.app.Sessions {
		if s.Archived || s.ParentID() != sid {
			continue
		}
		owner := strings.TrimSpace(s.Owner)
		if owner != "plume.subagents" && owner != "plume.side-chat" {
			continue
		}
		svChild := a.app.Views[s.ID]
		running := svChild != nil && svChild.Loading
		h = kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(h, owner), s.ID), s.Title), running)
	}
	return h
}

// readEnvBodyKey 直接消费 SessionEnvProjection（RefsRev/PlansRev）、BgJobsAndWakeupsRev 与 JobsPanel.EndpointsRev，
// 彻底消除对整条会话消息流与后台任务列表的每帧扫描，且剔除折叠偏好以保护分组折叠动画。
func (a *view) readEnvBodyKey(
	sid string,
	sv *state.SessionView,
	envState *envview.State,
	envRt *envview.RuntimeState,
) envBodyKey {
	_ = a.app.SidebarSignals().WatchSessions()
	_ = a.app.WatchStageNav()
	ps := a.app.PluginsSignals()
	pluginsDom := kit.FnvMixUint64(ps.WatchCatalog(), ps.WatchLightSlots())
	var allRefs bool
	if envState != nil {
		_ = envState.Version()
		allRefs = envState.AllReferences
	}
	var busyJobID, busyWakeupID string
	if envRt != nil {
		_ = envRt.Version()
		busyJobID = envRt.BusyJobID
		busyWakeupID = envRt.BusyWakeupID
	}
	var refsRev, plansRev uint64
	if sv != nil {
		proj := sv.EnsureEnvProjection()
		refsRev = proj.RefsRev()
		plansRev = proj.PlansRev()
	}
	var plugVer uint64
	if a.host.PluginSnapshotVersion != nil {
		plugVer = a.host.PluginSnapshotVersion()
	}
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	return envBodyKey{
		locale:        ui.Current().Locale(),
		hiddenKey:     strings.Join(prefs.Hidden, "\x00"),
		allRefs:       allRefs,
		busyJobID:     busyJobID,
		busyWakeupID:  busyWakeupID,
		refsRev:       refsRev,
		plansRev:      plansRev,
		bgJobsRev:     a.app.BgJobsAndWakeupsRev(),
		endpointsRev:  a.app.AgentRuntime.JobsPanel.EndpointsRev(),
		subSessHash:   a.envChildSessionsDigest(sid),
		pluginSnapVer: plugVer,
		pluginsDomain: pluginsDom,
	}
}

type envFootKey struct {
	locale    string
	hidden    bool
	compRev   uint64
	compCount int
}

func (a *view) readEnvFootKey(sv *state.SessionView) envFootKey {
	_ = a.app.SidebarSignals().WatchSessions()
	_ = a.app.WatchStageNav()
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	var compRev uint64
	var compCount int
	if sv != nil {
		proj := sv.EnsureEnvProjection()
		compRev = proj.CompactionRev()
		compCount = proj.CompactionCount()
	}
	return envFootKey{
		locale:    ui.Current().Locale(),
		hidden:    prefs.IsHidden(envreg.SectionCompactions),
		compRev:   compRev,
		compCount: compCount,
	}
}

type envOverlayCardKey struct {
	visible      bool
	sid          string
	cwd          string
	mode         envview.CardMode
	dockedActive bool
	open         bool
	quick        envQuickKey
	head         envHeadKey
	vcs          envVCSKey
	body         envBodyKey
	foot         envFootKey
}

// readEnvOverlayCardKey 聚合窄屏悬浮环境卡片的细粒度依赖键（不含分组折叠偏好），
// 宽屏并排态拒绝在悬浮槽位重复渲染，保证退场动画与分组折叠顺滑不断链。
func (a *view) readEnvOverlayCardKey(
	sid string,
	sv *state.SessionView,
	envState *envview.State,
	envRt *envview.RuntimeState,
	dockSlot, hasPaneHost bool,
) envOverlayCardKey {
	c := ui.Current()
	_ = envState.Version()
	_ = envRt.Version()
	prefs := a.app.Prefs.EnvironmentCardPrefs()
	mode := envview.ResolveCardMode(envState.LastStageWidth)
	if !dockSlot && hasPaneHost && mode == envview.ModeDocked {
		return envOverlayCardKey{}
	}
	open := envState.IsEffectiveOpen(mode, prefs)
	if !dockSlot && !open {
		if prog, moving, _ := envState.Motion.Sample(c.Now()); !moving && prog <= 0.001 {
			return envOverlayCardKey{}
		}
	}
	cwd := a.app.SessionCWD(sid)
	return envOverlayCardKey{
		visible:      true,
		sid:          sid,
		cwd:          cwd,
		mode:         mode,
		dockedActive: envState.IsDockedActive(),
		open:         open,
		quick:        a.readEnvQuickKey(cwd),
		head:         a.readEnvHeadKey(sid, cwd, envRt),
		vcs:          a.readEnvVCSKey(sid, cwd, envState),
		body:         a.readEnvBodyKey(sid, sv, envState, envRt),
		foot:         a.readEnvFootKey(sv),
	}
}
