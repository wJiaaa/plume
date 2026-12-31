// panel_view.go 导出原生侧边聊天顶层单标签面板渲染入口 BuildSideChatPane：
// 绝不绘制次级标签栏或底栏模型选择器；未绑定时展示居中空态与零焦点占位输入框，
// 绑定后挂载宿主 ChildPane 与无边框 TaskStrip（任务条更新绝不重建 ChildPane），并托管引文投递、快捷键与关闭确认弹窗。
package sidechat

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type paneController struct {
	app     *state.App
	host    *Host
	ref     statewf.PanelTabRef
	tab     *TabState
	opt     PaneOptions
	ctx     *ui.Context
	r       ui.Reader[theme.Palette]
	viewKey string
	mounted bool

	snapSig         *ui.Signal[collabdata.SideChatPanelSnapshot]
	boundChildSig   *ui.Signal[string]
	closeConfirmSig *ui.Signal[CloseConfirmState]
	localQuotesSig  *ui.Signal[[]collabdata.SideChatQuote]
	localDraftSig   *ui.Signal[string]
	errTextSig      *ui.Signal[string]
	creatingSig     *ui.Signal[bool]
	seenQuoteIDs    map[string]bool
}

// BuildSideChatPane 渲染指定标签引用的原生侧边聊天面板或独立弹出窗正文（须在 MyGo UI 主线程调用）。
func BuildSideChatPane(a *state.App, h *Host, ref statewf.PanelTabRef, opts ...PaneOptions) {
	var opt PaneOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	host := h.orEmpty()
	tab := host.ensureTab(ref)
	c := ui.Current()

	// TabState.ChildSessionID 是侧聊子会话绑定的唯一真源，快照仅作只读投影，绝不反写绑定态。
	initChild := strings.TrimSpace(tab.ChildSessionID)
	initSnap := sampleSnapshot(a, host, tab)

	ctrl := &paneController{
		app:             a,
		host:            host,
		ref:             ref,
		tab:             tab,
		opt:             opt,
		ctx:             c,
		r:               theme.Reader(),
		viewKey:         fmt.Sprintf("sidechat-pane-%d-%s", ref.ID, collabdata.SanitizeKey(cmp.Or(ref.Owner.WindowID, "main"))),
		mounted:         true,
		snapSig:         ui.NewSignalFunc(initSnap, collabdata.SideChatPanelSnapshot.Equal),
		boundChildSig:   ui.NewSignal(initChild),
		closeConfirmSig: ui.NewSignal(tab.CloseConfirm),
		localQuotesSig:  ui.NewSignalFunc([]collabdata.SideChatQuote(nil), slices.Equal),
		localDraftSig:   ui.NewSignal(""),
		errTextSig:      ui.NewSignal(strings.TrimSpace(tab.LastError)),
		creatingSig:     ui.NewSignal(false),
		seenQuoteIDs:    make(map[string]bool),
	}

	tab.onStateOwner++
	owner := tab.onStateOwner
	tab.onStateChange = ctrl.refreshFromHost
	var unsubLocal func()
	if host.WatchLocal != nil && c != nil {
		unsubLocal = host.WatchLocal(c, ctrl.refreshFromHost)
	}
	if host.OnVisibilityChange != nil && ctrl.peekShown() {
		host.OnVisibilityChange(ref.ID, initChild, true)
	}

	ui.OnCleanup(func() {
		ctrl.mounted = false
		// 因为跨窗移交或同标签视图重挂期间新视图可能先于旧视图清理完成挂载，
		// 所以仅在归属代际仍属于本次控制器时清空回调，避免误断新视图状态同步。
		if tab.onStateOwner == owner {
			tab.onStateChange = nil
		}
		if unsubLocal != nil {
			unsubLocal()
		}
	})

	// 挂载后经 c.Post 异步投递待处理引文，并在未绑定且存在占位输入框时自动创建子会话，避免视图构建期内写宿主信号触发 OwnedWrites。
	if c != nil {
		c.Post(func() {
			if !ctrl.mounted {
				return
			}
			ctrl.flushPendingQuotes()
			if ctrl.boundChildSig.Peek() == "" && host.BuildPendingComposer != nil && host.CreateSideChat != nil {
				ctrl.startNewChildSession()
			}
		})
	}

	ctrl.buildRoot()
}

func (c *paneController) peekShown() bool {
	if c.opt.Shown != nil {
		return c.opt.Shown.Peek()
	}
	return c.tab == nil || c.tab.Visible
}

func (c *paneController) readShown() bool {
	if c.opt.Shown != nil {
		return c.opt.Shown.Get()
	}
	return c.tab == nil || c.tab.Visible
}

func (c *paneController) resolveParentID() string {
	fallback := ""
	if c.app != nil {
		fallback = c.app.PanelSessionID()
	}
	if c.tab != nil {
		if id := c.tab.Owner.ResolveSessionID(fallback); id != "" {
			return id
		}
	}
	return cmp.Or(strings.TrimSpace(c.snapSig.Peek().ParentSessionID), strings.TrimSpace(fallback))
}

func (c *paneController) refreshFromHost() {
	if !c.mounted {
		return
	}
	snap := sampleSnapshot(c.app, c.host, c.tab)
	childID := strings.TrimSpace(c.tab.ChildSessionID)
	if t := strings.TrimSpace(snap.Title); t != "" {
		c.tab.Title = t
	}
	c.snapSig.Set(snap)
	c.boundChildSig.Set(childID)
	c.closeConfirmSig.Set(c.tab.CloseConfirm)
	if errMsg := strings.TrimSpace(c.tab.LastError); errMsg != "" {
		c.tab.LastError = ""
		c.errTextSig.Set(errMsg)
	}
	if len(c.tab.PendingQuotes) > 0 || len(snap.PendingQuotes) > 0 {
		if c.ctx != nil {
			c.ctx.Post(func() {
				if c.mounted {
					c.flushPendingQuotes()
				}
			})
		} else {
			c.flushPendingQuotes()
		}
	}
}

func (c *paneController) flushPendingQuotes() {
	childID := strings.TrimSpace(c.boundChildSig.Peek())
	if childID == "" {
		return
	}
	var pending []collabdata.SideChatQuote
	if len(c.tab.PendingQuotes) > 0 {
		pending = append(pending, c.tab.PendingQuotes...)
		c.tab.PendingQuotes = nil
	}
	if snapQuotes := c.snapSig.Peek().PendingQuotes; len(snapQuotes) > 0 {
		pending = append(pending, snapQuotes...)
	}
	for _, q := range pending {
		text := strings.TrimSpace(q.Text)
		if text == "" {
			continue
		}
		if q.SessionID != "" && q.SessionID != childID {
			continue
		}
		if q.QuoteID != "" {
			if c.seenQuoteIDs[q.QuoteID] {
				continue
			}
			c.seenQuoteIDs[q.QuoteID] = true
		}
		if c.host.AddChildQuote != nil && c.host.AddChildQuote(c.ref.ID, childID, text, q.FromRole) {
			continue
		}
		cur := slices.Clone(c.localQuotesSig.Peek())
		dup := slices.ContainsFunc(cur, func(existing collabdata.SideChatQuote) bool {
			return (q.QuoteID != "" && existing.QuoteID == q.QuoteID) || existing.Text == text
		})
		if !dup {
			cur = append(cur, collabdata.SideChatQuote{
				QuoteID:   q.QuoteID,
				SessionID: childID,
				Text:      text,
				FromRole:  q.FromRole,
			})
			c.localQuotesSig.Set(cur)
		}
	}
}

func (c *paneController) startNewChildSession() {
	if !c.mounted || c.creatingSig.Peek() || c.host.CreateSideChat == nil {
		return
	}
	parentID := c.resolveParentID()
	if parentID == "" {
		c.errTextSig.Set(locales.SideChatRequiresActiveSession())
		return
	}
	c.creatingSig.Set(true)
	c.errTextSig.Set("")
	c.host.CreateSideChat(parentID, "", func(childSessionID string, err error) {
		if !c.mounted {
			return
		}
		c.creatingSig.Set(false)
		if err != nil {
			c.errTextSig.Set(err.Error())
			return
		}
		BindChildSession(c.host, c.ref.ID, childSessionID, "")
	})
}

func (c *paneController) buildRoot() {
	ui.Column().Key(c.viewKey).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip),
		s.Background(s.Palette.Background),
	).Children(func() {
		c.buildScopedShortcuts()
		c.buildErrorBanner()
		c.buildMainBody()
		c.buildCloseConfirmOverlay()
	})
}

func (c *paneController) buildScopedShortcuts() {
	ui.Show(c.readShown, func() {
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyN, func() {
			parentID := c.resolveParentID()
			if parentID != "" && c.host.OpenNewTab != nil {
				c.host.OpenNewTab(parentID)
			}
		})
		ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyW, func() {
			if c.host.RequestClosePanelTab != nil {
				c.host.RequestClosePanelTab(c.ref.ID)
				return
			}
			RequestCloseTab(c.host, c.ref.ID)
		})
	})
}

// buildMainBody 严格仅按 boundChildSig 切换子对话窗格，任务条更新绝不重建 BuildChild。
func (c *paneController) buildMainBody() {
	ui.Column().Key(c.viewKey+"-body-host").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(c.boundChildSig.Get, func(childSessionID string) {
			if childSessionID == "" {
				c.buildUnboundBody()
				return
			}
			if c.host.BuildChild != nil {
				ref := c.ref
				if c.tab != nil {
					ref.Owner = c.tab.Owner
				}
				ui.Column().Key(c.viewKey+"-child-"+collabdata.SanitizeKey(childSessionID)).Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
				).Children(func() {
					c.buildLocalQuoteBar()
					if !c.host.BuildChild(ref, childSessionID, c.buildTaskStrip) {
						c.buildEmptyCenter(c.viewKey+"-unavailable", true)
					}
				})
				return
			}
			c.buildFallbackChildPane(childSessionID)
		})
	})
}

func (c *paneController) buildUnboundBody() {
	ui.Column().Key(c.viewKey+"-unbound").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		c.buildEmptyCenter(c.viewKey, c.host.BuildPendingComposer == nil)
		if c.host.BuildPendingComposer != nil {
			c.host.BuildPendingComposer()
		}
		c.buildTaskStrip()
	})
}

func (c *paneController) buildEmptyCenter(keyPrefix string, showStartBtn bool) {
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space12),
	).Children(func() {
		BuildEmptyState(keyPrefix + "-empty")
		if showStartBtn && c.host.CreateSideChat != nil {
			action.Button(action.ButtonSpec{
				Key:      keyPrefix + "-start-btn",
				Icon:     icons.Plus,
				Label:    locales.SideChatStartButton,
				Tone:     action.ToneSecondary,
				Size:     action.SizeSM,
				Disabled: c.creatingSig.Get,
				OnClick:  c.startNewChildSession,
			})
		}
	})
}

func sampleSnapshot(a *state.App, h *Host, st *TabState) collabdata.SideChatPanelSnapshot {
	if h == nil || h.Snapshot == nil || st == nil {
		return collabdata.SideChatPanelSnapshot{}
	}
	fallback := ""
	if a != nil {
		fallback = a.PanelSessionID()
	}
	parentID := st.Owner.ResolveSessionID(fallback)
	return h.Snapshot(st.ID, parentID, st.ChildSessionID)
}
