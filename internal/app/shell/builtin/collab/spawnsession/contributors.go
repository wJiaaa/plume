// contributors.go 实现 EnvironmentSectionContributor（started-sessions order 40「关联会话」）、
// SettingsContributor（「另开会话前先问我」offers 持久化开关）与 CommandContributor（Cmd+K 查看关联会话）。
package spawnsession

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// SectionStartedSessions 是环境卡片中「关联会话」分区的唯一标识。
	SectionStartedSessions environment.SectionID = "started-sessions"
	// SectionStartedSessionsOrder 规定「关联会话」在环境卡片后台区的固定排序（40）。
	SectionStartedSessionsOrder = 40
)

// --- EnvironmentSectionContributor ---

// EnvironmentSections 向会话右上角环境卡片贡献「关联会话」（started-sessions, order 40）分区快照，
// 展示全部派生顶层会话的状态、耗时与点击跳转能力。
func (p *Plugin) EnvironmentSections(req stateplugins.EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return nil
	}
	children := p.spawnedChildrenOf(req.SessionID)
	if len(children) == 0 {
		return nil
	}
	txt := stringsForMessages(m)
	now := p.svc.Now()

	states := make([]linkedSessionState, 0, len(children))
	runningCount := 0
	waitingCount := 0
	for _, ch := range children {
		st := p.inspectLinkedSession(ch, now)
		if st.running {
			runningCount++
		}
		if st.waiting {
			waitingCount++
		}
		states = append(states, st)
	}

	snap := environment.SectionSnapshot{
		ID:         SectionStartedSessions,
		Place:      environment.PlaceBackground,
		Order:      SectionStartedSessionsOrder,
		Label:      txt.envSectionTitle,
		ShowCount:  true,
		ItemCount:  len(states),
		HasContent: true,
		Running:    runningCount > 0 || waitingCount > 0,
		Attention:  txt.envAttention(waitingCount),
		Render: func(c *ui.Context, pal theme.Palette) {
			p.renderLinkedSessionsSection(c, pal, m, states)
		},
	}
	return []environment.SectionSnapshot{snap}
}

func (p *Plugin) renderLinkedSessionsSection(c *ui.Context, pal theme.Palette, m locales.Messages, states []linkedSessionState) {
	txt := stringsFor(c, m)
	ringCol := environment.CardSurfaceColor(pal)
	ui.Column(c.Key("env-started-sessions")).FillWidth().Gap(theme.Space2).Children(func() {
		for _, item := range states {
			st := item
			sid := st.summary.ID
			title := strings.TrimSpace(st.summary.Title)
			if title == "" {
				title = sid
			}
			statusLabel := p.linkedStatusWord(st, txt)
			detail := statusLabel
			if st.summary.SpawnedFromMeta != nil && strings.TrimSpace(st.summary.SpawnedFromMeta.Name) != "" {
				detail = "@" + strings.TrimSpace(st.summary.SpawnedFromMeta.Name) + " · " + statusLabel
			}
			if st.waiting && st.waitingTitle != "" {
				detail = statusLabel + " · " + st.waitingTitle
			}
			fact := st.elapsed
			if fact == "" {
				fact = statusLabel
			}
			table.EnvironmentRow(c, pal, table.EnvironmentRowSpec{
				Key:       "env-spawned-" + sid,
				Icon:      icons.GitFork,
				Title:     title,
				Detail:    detail,
				Fact:      fact,
				Running:   st.running,
				RingColor: ringCol,
				Urgent:    st.waiting,
				Tip:       txt.cardOpenTip,
				OnClick: func() {
					p.openSession(sid)
				},
			})
		}
	})
}

func (*Plugin) linkedStatusWord(st linkedSessionState, txt uiStrings) string {
	switch {
	case st.summary.Archived:
		return txt.statusArchived
	case st.waiting:
		return txt.statusWaiting
	case st.running:
		return txt.statusRunning
	case st.failed:
		return txt.statusFailed
	default:
		return txt.statusDone
	}
}

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件」渲染「另开会话前先问我」（offers）持久化开关。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	txt := stringsFor(c, m)
	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}
	on := p.OffersEnabled()

	ui.Row(c.Key("spawnsession-settings-offers")).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, txt.settingsOffersName).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			ui.Text(c, txt.settingsOffersDesc).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
		})
		toggleLabel := "开关：" + txt.settingsOffersName
		if isEnglishContext(c, m) {
			toggleLabel = "Toggle: " + txt.settingsOffersName
		}
		form.Switch(c, pal, "spawnsession-offers-switch", toggleLabel, on, reduced, func(next bool) {
			p.SetOffersEnabled(next)
		})
	})
}

// --- CommandContributor ---

// CmdKEntries 向 Cmd+K 命令面板注册「查看关联会话」入口及当前会话各派生会话的快速跳转项。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	txt := stringsForMessages(m)
	children := p.spawnedChildrenOf(sessionID)

	entries := make([]stateplugins.PluginCmdKEntry, 0, 1+len(children))
	entries = append(entries, stateplugins.PluginCmdKEntry{
		ID:       "spawnsession-view-linked",
		Group:    m.CmdKGroupAction(),
		Title:    txt.cmdViewLinkedTitle,
		Subtitle: txt.cmdLinkedSubtitle(len(children)),
		Keywords: []string{"spawn", "linked", "sessions", "关联会话", "派生", "移交"},
		Icon:     icons.GitFork,
		Run: func(_ *ui.Context) {
			if len(children) == 0 {
				p.notifyToast(txt.cmdViewLinkedEmpty, false)
				return
			}
			// 按优先级 waiting > running > 最新 跳转到最需要关注的关联会话。
			target := children[len(children)-1].ID
			bestRank := 0
			now := p.svc.Now()
			for i := len(children) - 1; i >= 0; i-- {
				st := p.inspectLinkedSession(children[i], now)
				rank := 0
				if st.waiting {
					rank = 2
				} else if st.running {
					rank = 1
				}
				if rank > bestRank {
					bestRank = rank
					target = children[i].ID
				}
			}
			p.openSession(target)
		},
	})

	for _, ch := range children {
		child := ch
		title := strings.TrimSpace(child.Title)
		if title == "" {
			title = child.ID
		}
		entries = append(entries, stateplugins.PluginCmdKEntry{
			ID:       "spawnsession-open-" + child.ID,
			Group:    txt.envSectionTitle,
			Title:    title,
			Subtitle: txt.cmdOpenLinkedSub,
			Keywords: []string{"linked", "spawn", "关联会话", title},
			Icon:     icons.ArrowUpRight,
			Run: func(_ *ui.Context) {
				p.openSession(child.ID)
			},
		})
	}
	return entries
}

// SlashCommands 本插件不注册斜杠命令。
func (*Plugin) SlashCommands(_ locales.Messages) []commands.Entry { return nil }

// HandleGlobalShortcut 本插件不占用全局快捷键。
func (*Plugin) HandleGlobalShortcut(_ *ui.Context, _ string) bool { return false }
