package shell

import (
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/assets"
	"plume/internal/ui/chat"
	"plume/internal/ui/design"
	"plume/internal/ui/settings"
	"plume/internal/ui/sidebar"
)

// brandLogoBitmap 由主壳从 internal/assets 解码并注入给欢迎页与关于页，
// 使 design、chat、settings 均无需直接依赖 internal/assets。
var brandLogoBitmap = mustDecodeBrandLogo()

func mustDecodeBrandLogo() *ui.Bitmap {
	bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG())
	if err != nil {
		panic(err)
	}
	return bmp
}

// View 绘制主窗口：通高侧栏、右侧圆角对话卡片、红绿灯旁导航/侧栏开关以及按顺序堆叠的弹层。
func (a *App) View(c *ui.Context) {
	accent := design.AccentPresets[a.prefs.Accent].Color
	p := design.PlumePalette(c.Theme().Dark, accent, 0.6)

	// ⌘, 设置，⌘B 侧栏，⌘N 新对话，Esc 停下这一轮。
	if !a.settings.Open {
		if c.Shortcut(ui.Cmd, ui.KeyComma) {
			a.settings.Open = true
		}
		if c.Shortcut(ui.Cmd, ui.KeyB) {
			a.sidebar.Open = !a.sidebar.Open
		}
		if c.Shortcut(ui.Cmd, ui.KeyN) {
			a.openSession("")
		}
		if c.Shortcut(0, ui.KeyEscape) && !a.picker.Open() {
			a.stopCurrent()
		}
	}

	c.Root().Background(p.WindowBg)
	bar := c.TitleBar()
	topBarH := max(bar.Height, design.MainToolbarHeight)
	// 后退、前进固定排在红绿灯右侧；侧栏收起时侧栏开关退到前进按钮右边。
	var navStartX float32
	if runtime.GOOS == "darwin" {
		// macOS：排在红绿灯右侧；全屏或未回报红绿灯时按默认红绿灯宽度留位。
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		} else {
			navStartX = 86
		}
	} else {
		// Windows、Linux：系统按钮在右上角，左端直接排后退、前进和侧栏开关。
		navStartX = max(bar.Left+10, float32(10))
	}
	const navButtonsWidth float32 = 28*2 + 4
	toggleCollapsedX := navStartX + navButtonsWidth + 4

	root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch).Background(p.WindowBg)
	target := float32(0)
	if a.sidebar.Open {
		target = 1
	}
	// 弹簧参数取自 go-motion demo：半路反向时接着当前速度走。Bounce 0.06 只冲过约 0.02%，
	// 宽度多出不到 0.1px，收起时冲到 0 以下的那点由 buildSidebar 的 0 宽分支接住。
	openProgress := root.AnimateTo("sidebar-open", target, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}})
	winW, _ := c.Size()
	sidebarW, maxSidebarW := sidebar.WidthFor(a.prefs.SidebarWidth, winW)
	pickerProps := a.pickerProps()
	_, hasModel := a.activeModel()

	root.Children(func() {
		var resizeEdgeActive bool
		sidebarW, resizeEdgeActive = a.sidebar.BuildResizer(c, winW, a.prefs.SidebarWidth, sidebarW, maxSidebarW, openProgress,
			func(w float32) { a.prefs.SidebarWidth = w },
			a.savePreferences,
		)

		items := make([]sidebar.Item, len(a.sessions))
		for i, summary := range a.sessions {
			items[i] = sidebar.Item{
				ID:        summary.ID,
				Title:     summary.Title,
				UpdatedAt: time.UnixMilli(summary.UpdatedAt),
				Running:   a.isRunning(summary.ID),
			}
		}
		a.sidebar.BuildSidebar(c, p, sidebar.Props{
			TopBarHeight:     topBarH,
			Width:            sidebarW,
			OpenProgress:     openProgress,
			CurrentID:        a.currentID,
			SettingsOpen:     a.settings.Open,
			Items:            items,
			OnNewChat:        func() { a.openSession("") },
			OnSelectSession:  a.openSession,
			OnToggleSettings: func() { a.settings.Open = !a.settings.Open },
		})

		// 右边一整块圆角卡片，顶行是标题；侧栏收起时卡片左边留出外圈，标题右移让开浮着的导航按钮和侧栏开关。
		ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
			Padding(design.CardInset, design.CardInset, design.CardInset, design.CardInset*(1-openProgress)).Children(func() {
			// 收起时顶行标题要让开红绿灯、后退/前进和浮着的侧栏开关：开关右边再空 10px。
			cardLeft := design.CardInset * (1 - openProgress)
			collapsedPad := max(float32(14), toggleCollapsedX+28+10-cardLeft-1)
			titlePadLeft := 14 + (1-openProgress)*(collapsedPad-14)
			titlePadRight := max(float32(10), bar.Right+8-design.CardInset)

			mainFrame := ui.Column(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().
				Radius(p.RCard).Border(1, p.LineFloat).Background(p.Shell).Clip()
			edgeTarget := float32(0)
			if resizeEdgeActive {
				edgeTarget = 1
			}
			edgeAlpha := mainFrame.AnimateTo("sidebar-resize-edge", edgeTarget, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
			if edgeAlpha > 0.005 {
				maxAlpha := float32(0.14)
				if p.Dark {
					maxAlpha = 0.16
				}
				edgeColor := p.Ink.Alpha(maxAlpha * edgeAlpha)
				// 悬停或拖动分界时只在卡片左侧直边和圆角内侧微提对比度，不画额外拖拽把手。
				mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Clip(r, p.RCard, func() {
						painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, edgeColor, 0)
					})
				})
			}
			mainFrame.Children(func() {
				// 顶行和红绿灯垂直居中对齐：卡片顶上让出了 cardInset，这里再少 cardInset。
				ui.Row(c.Key("chat-top-row")).Height(topBarH-2*design.CardInset).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(10).
					Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
					ui.Text(c, a.currentTitle()).FontSize(14).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Row(c.Key("workspace-body-row")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
					current := a.currentView()
					a.chat.BuildPane(c, p, chat.PaneProps{
						Session:   current,
						Running:   a.isViewRunning(current),
						HasModel:  hasModel,
						CanSend:   hasModel && a.backend != nil,
						ErrorText: a.errorText,
						BrandLogo: brandLogoBitmap,
						ModelTrigger: func(c *ui.Context, p design.Palette) {
							a.picker.BuildTrigger(c, p, pickerProps)
						},
						OnDismissError: func() { a.errorText = "" },
						OnSend:         a.send,
						OnStop:         a.stopCurrent,
						OnConnectMagpie: func() {
							a.settings.Section = settings.SecModels
							a.settings.Open = true
						},
					})
					a.buildPluginSurfaces(c, p)
				})
			})
		})

		sidebar.BuildNavButtons(c, p, navStartX, topBarH, a.historyIdx > 0, a.historyIdx < len(a.history)-1,
			func() { a.stepHistory(-1) },
			func() { a.stepHistory(1) },
		)
		a.sidebar.BuildToggle(c, p, toggleCollapsedX, topBarH, sidebarW, openProgress, func() {
			a.sidebar.Open = !a.sidebar.Open
		})
	})

	// mygo 只在这一帧调过 ui.Overlay 时才建浮层的根节点。关掉最后一个弹层的那一帧要是没有它，
	// 弹层连父元素一起没了，退场就不播；所以每帧都要一次，让关掉的弹层在里面播完 Exit。
	ui.Overlay(c, func() {})
	a.picker.BuildMenu(c, p, false, pickerProps)

	modelSummaries := make([]settings.ModelSummary, len(a.models))
	defaultID := "magpie/" + a.gateway.DefaultModel
	for i, m := range a.models {
		modelSummaries[i] = settings.ModelSummary{
			ID:        m.ID,
			ModelID:   m.ModelID,
			Name:      m.Name,
			Window:    m.Window,
			IsDefault: m.ID == defaultID,
		}
	}
	a.settings.BuildOverlay(c, p, settings.Props{
		Theme:             a.prefs.Theme,
		Accent:            a.prefs.Accent,
		ModelMenuOpen:     a.picker.Open(),
		Connected:         a.gateway.Connected,
		GatewayModelCount: len(a.gateway.Models),
		GatewayError:      a.gatewayError,
		AgentDir:          a.agentDir,
		DataDir:           a.dataDir,
		HasActiveModel:    hasModel,
		Models:            modelSummaries,
		BrandLogo:         brandLogoBitmap,
		ModelSelect: func(c *ui.Context, p design.Palette) {
			a.picker.BuildSettingsSelect(c, p, pickerProps)
		},
		OnClose: a.picker.Close,
		OnChangeTheme: func(theme string) {
			a.prefs.Theme = theme
			mygo.Theme.SetSource(mygo.ThemeSource(theme))
			a.savePreferences()
		},
		OnChangeAccent: func(index int) {
			a.prefs.Accent = index
			a.savePreferences()
		},
	})
	a.picker.BuildMenu(c, p, true, pickerProps)
}
