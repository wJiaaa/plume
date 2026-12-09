// contributors.go 实现 EnvironmentSectionContributor（started-sessions order 40「关联会话」）、
// GeneralSettingsContributor（常规设置页「另开会话前先问我」offers 开关）与 CommandContributor（Cmd+K 查看关联会话）。
package spawnsession

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// SectionStartedSessions 是环境卡片中「关联会话」分区的唯一标识。
	SectionStartedSessions environment.SectionID = "started-sessions"
	// SectionStartedSessionsOrder 规定「关联会话」在环境卡片产出区的固定排序（40）。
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
		Place:      environment.PlaceOutput,
		Order:      SectionStartedSessionsOrder,
		Label:      txt.envSectionTitle,
		ShowCount:  false,
		ItemCount:  len(states),
		HasContent: true,
		Running:    runningCount > 0 || waitingCount > 0,
		Attention:  txt.envAttention(waitingCount),
		Render: func() {
			p.renderLinkedSessionsSection(m, states)
		},
	}
	return []environment.SectionSnapshot{snap}
}

func (p *Plugin) renderLinkedSessionsSection(m locales.Messages, states []linkedSessionState) {
	readTxt := readStringsForUI(currentUIContext(), m)
	anyRunning := false
	for _, st := range states {
		if st.running {
			anyRunning = true
			break
		}
	}

	var tickSig *ui.Signal[uint64]
	if anyRunning {
		tickSig = ui.NewSignal[uint64](0)
		if c := currentUIContext(); c != nil {
			var cancel func()
			var schedule func()
			schedule = func() {
				cancel = c.After(time.Second, func() {
					tickSig.Update(func(v uint64) uint64 { return v + 1 })
					schedule()
				})
			}
			schedule()
			ui.OnCleanup(func() {
				if cancel != nil {
					cancel()
				}
			})
		}
	}

	renderRow := func(st linkedSessionState, txt uiStrings, now time.Time) {
		sid := st.summary.ID
		title := strings.TrimSpace(st.summary.Title)
		if title == "" {
			title = sid
		}
		statusLabel := p.linkedStatusWord(st, txt)
		fact := statusLabel
		if st.running {
			elapsed := formatLinkedDuration(st.summary, true, now)
			if elapsed == "" {
				elapsed = st.elapsed
			}
			if elapsed != "" {
				fact = statusLabel + " · " + elapsed
			}
		}
		table.EnvironmentRow(table.EnvironmentRowSpec{
			Key:     "env-spawned-" + sid,
			Icon:    icons.MessageSquarePlus,
			Title:   title,
			Fact:    fact,
			Running: st.running,
			Tip:     txt.cardOpenTip,
			OnClick: func() {
				p.openSession(sid)
			},
		})
	}

	ui.Column().Key("env-started-sessions").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		for _, item := range states {
			st := item
			if st.running && tickSig != nil {
				ui.DynamicOn(func() [2]uint64 {
					enFlag := uint64(0)
					if readTxt().envSectionTitle == "Related chats" {
						enFlag = 1
					}
					return [2]uint64{tickSig.Get(), enFlag}
				}, func([2]uint64) {
					renderRow(st, ui.Untrack(readTxt), p.svc.Now())
				})
				continue
			}
			ui.DynamicOn(func() bool { return readTxt().envSectionTitle == "Related chats" }, func(bool) {
				renderRow(st, ui.Untrack(readTxt), p.svc.Now())
			})
		}
	})
}

func (p *Plugin) hasSessionBackgroundWork(sid string) bool {
	if p == nil || p.app == nil || strings.TrimSpace(sid) == "" {
		return false
	}
	id := strings.TrimSpace(sid)
	if p.app.RT != nil {
		if p.app.RT.BgJobs != nil && p.app.RT.BgJobs.PendingCount(id) > 0 {
			return true
		}
		if p.app.RT.ChildTasks != nil {
			if cnt, _ := p.app.RT.ChildTasks.PendingSummary(id); cnt > 0 {
				return true
			}
		}
		if p.app.RT.Waiters != nil {
			if cnt, _ := p.app.RT.Waiters.PendingSummary(id); cnt > 0 {
				return true
			}
		}
	}
	for _, s := range p.app.Sessions {
		if s.ParentSessionID == id && s.IsSubsession() && p.app.IsRunning(s.ID) {
			return true
		}
	}
	return false
}

func (*Plugin) linkedStatusWord(st linkedSessionState, txt uiStrings) string {
	switch {
	case st.summary.Archived:
		return txt.statusArchived
	case st.waiting:
		return txt.statusWaiting
	case st.running:
		return txt.statusRunning
	case st.stopped:
		return txt.statusStopped
	case st.failed:
		return txt.statusFailed
	case st.done:
		return txt.statusDone
	default:
		return txt.statusStarted
	}
}

// --- GeneralSettingsContributor ---

// BuildGeneralSettingsRows 在「设置 › 常规」行为分组渲染「另开会话前先问我」（offers）持久化开关（对齐 Electron page: "general"）。
func (p *Plugin) BuildGeneralSettingsRows(m locales.Messages) {
	if !p.enabled.Load() {
		return
	}
	readTxt := readStringsForUI(currentUIContext(), m)
	appReduced := !theme.IsBound() && p.app != nil && p.app.ReduceMotion()
	revSig := p.mountUISignal()
	ui.Show(func() bool {
		_ = revSig.Get()
		return p.enabled.Load()
	}, func() {
		checkedSig := ui.NewSignal(p.OffersEnabled())
		ui.DynamicOn(func() bool { return readTxt().envSectionTitle == "Related chats" }, func(en bool) {
			txt := ui.Untrack(readTxt)
			toggleLabel := "开关：" + txt.settingsOffersName
			if en {
				toggleLabel = "Toggle: " + txt.settingsOffersName
			}
			kit.SettingsRow(txt.settingsOffersName, txt.settingsOffersDesc, func() {
				kit.SettingsSwitch("spawnsession-offers-switch", toggleLabel, checkedSig, appReduced, func(next bool) {
					p.SetOffersEnabled(next)
				})
			})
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
		Run: func() {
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
			Run: func() {
				p.openSession(child.ID)
			},
		})
	}
	return entries
}

// SlashCommands 本插件不注册斜杠命令。
func (*Plugin) SlashCommands(_ locales.Messages) []commands.Entry { return nil }

// HandleGlobalShortcut 本插件不占用全局快捷键。
func (*Plugin) HandleGlobalShortcut(_ string) bool { return false }
