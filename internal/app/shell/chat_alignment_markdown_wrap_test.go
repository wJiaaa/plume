// chat_alignment_markdown_wrap_test.go 验证 Markdown 表格列宽换行切换定位与窄列宽内容自适应折行。
package shell

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

func TestMarkdownTableWidthAndWrapTogglePlacement(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	now := time.Now().UnixMilli()

	// 准备一张窄表（不溢出，复现「旁路：配置与状态」场景）和一张宽表（必然横向溢出）。
	md := strings.Join([]string{
		"**旁路：配置与状态**",
		"",
		"| 数据 | 位置 | 更新方式 |",
		"| --- | --- | --- |",
		"| 会话 | `sessions/sessions.db` | 每次追加/节流更新，同步写 |",
		"| 偏好 | `preferences.json` | 后台按序写临时文件再 rename |",
		"",
		"**宽表：横向溢出与换行切换**",
		"",
		"| 维度 | 旧实现路径 | 当前 MyGo 实现 | 补充说明 |",
		"| --- | --- | --- | --- |",
		"| 主进程与渲染 | `apps/desktop/src/main/index.ts` 与渲染进程 RPC | 单进程 goroutine 配合 `Window.Update` 回到主线程绘制 | 列宽超过阅读栏时应出现框内横滚并在表头右上角浮出换行开关 |",
		"| 持久化存储 | `~/.plume/sessions/sessions.db` 与 `settings.json` | `~/.plume-mygo/sessions/sessions.db` 与 `preferences.json` | 切换自动换行后表头与正文各列应保持垂直对齐且按钮留在表框内 |",
	}, "\n")

	s := seedTestSession(t, h, "Markdown 表格宽度与换行按钮定位", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "展示窄表与宽表"}}, Timestamp: now - 5_000},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: md}},
			StopReason: llm.StopDone,
			Timestamp:  now - 2_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载 Markdown 表格测试会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	findTables := func() []ui.AccessInfo {
		var out []ui.AccessInfo
		for _, a := range h.tester.AccessAll() {
			if a.Role == ui.RoleTable {
				out = append(out, a)
			}
		}
		return out
	}

	tables := findTables()
	if len(tables) != 2 {
		t.Fatalf("应渲染 2 张 Markdown 表格，实际找到 %d 张", len(tables))
	}
	narrowTbl, wideTbl := tables[0], tables[1]

	// 1. 窄表未溢出：应按栏宽铺满（不再缩成比阅读栏窄半截的盒子），且悬停时不应弹出「横向滚动」或「自动换行」按钮。
	if narrowTbl.Bounds.W < 600 {
		t.Fatalf("窄表应铺满阅读栏外框而非收缩到内容宽度，实际宽度=%.1f（bounds=%+v）", narrowTbl.Bounds.W, narrowTbl.Bounds)
	}
	h.tester.MoveTo(ui.Point{X: narrowTbl.Bounds.X + 40, Y: narrowTbl.Bounds.Y + 16})
	h.tester.Frame()
	// 溢出的另一张表保留可 Tab 到达的按钮；只检查窄表自身的区域。
	for _, btn := range h.tester.AccessAll() {
		if (btn.Name == "自动换行" || btn.Name == "横向滚动") && narrowTbl.Bounds.Contains(ui.Point{X: btn.Bounds.X, Y: btn.Bounds.Y}) {
			t.Fatalf("未横向溢出的窄表悬停时不应显示切换按钮 %q，却在 %+v 出现", btn.Name, btn.Bounds)
		}
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-narrow-hover.png", h.tester)
	}

	// 2. 宽表默认自动折行：初始表宽应与阅读栏齐平、表头与正文 4 列严格对齐，悬停时显示「横向滚动」按钮且落在表框右上角表头内。
	visibleLeft := narrowTbl.Bounds.X
	visibleRight := narrowTbl.Bounds.X + narrowTbl.Bounds.W
	if diff := wideTbl.Bounds.W - narrowTbl.Bounds.W; diff < -2 || diff > 2 {
		t.Fatalf("默认折行态宽表宽度应与栏宽一致：wrappedW=%.1f narrowW=%.1f", wideTbl.Bounds.W, narrowTbl.Bounds.W)
	}
	h.tester.MoveTo(ui.Point{X: visibleLeft + 40, Y: wideTbl.Bounds.Y + 16})
	h.tester.Frame()
	scrollBtn, ok := h.tester.Find("横向滚动")
	if !ok {
		t.Fatalf("悬停默认折行态的宽表后应显示「横向滚动」按钮，画面上是 %q", h.tester.Texts())
	}
	if scrollBtn.X < visibleLeft || scrollBtn.X+scrollBtn.W > visibleRight+0.5 {
		t.Fatalf("「横向滚动」按钮超出表格可见水平范围：btn=%+v visibleX=[%.1f, %.1f]", scrollBtn, visibleLeft, visibleRight)
	}
	if rightInset := visibleRight - (scrollBtn.X + scrollBtn.W); rightInset < 4 || rightInset > 12 {
		t.Fatalf("「横向滚动」按钮应紧贴表框内侧右上角，实际距右缘=%.1f（btn=%+v visibleRight=%.1f）", rightInset, scrollBtn, visibleRight)
	}
	if scrollBtn.Y < wideTbl.Bounds.Y || scrollBtn.Y+scrollBtn.H > wideTbl.Bounds.Y+42 {
		t.Fatalf("「横向滚动」按钮应位于表头高度内：btn=%+v tableY=%.1f", scrollBtn, wideTbl.Bounds.Y)
	}

	// 核验默认折行态下宽表表头 4 列与首行正文 4 列左右边界严格对齐。
	var wideHeadCells, wideBodyCells []ui.AccessInfo
	for _, a := range h.tester.AccessAll() {
		if a.Bounds.Y < wideTbl.Bounds.Y-1 || a.Bounds.Y > wideTbl.Bounds.Y+wideTbl.Bounds.H+1 {
			continue
		}
		if a.Role == ui.RoleColumnHeader {
			wideHeadCells = append(wideHeadCells, a)
		} else if a.Role == ui.RoleCell && len(wideBodyCells) < 4 {
			wideBodyCells = append(wideBodyCells, a)
		}
	}
	if len(wideHeadCells) != 4 || len(wideBodyCells) != 4 {
		t.Fatalf("折行态宽表应有 4 个表头单元格和至少 4 个正文单元格：head=%d body=%d", len(wideHeadCells), len(wideBodyCells))
	}
	for i := range 4 {
		dx := wideHeadCells[i].Bounds.X - wideBodyCells[i].Bounds.X
		dw := wideHeadCells[i].Bounds.W - wideBodyCells[i].Bounds.W
		if dx < -1 || dx > 1 || dw < -1 || dw > 1 {
			t.Fatalf("折行态第 %d 列表头与正文未对齐：head=%+v body=%+v", i, wideHeadCells[i].Bounds, wideBodyCells[i].Bounds)
		}
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-wide-wrapped.png", h.tester)
	}

	// 3. 点击切换为横向滚动：按钮变为「自动换行」并留在表框右上角，未裁剪内容宽度明显超出阅读栏且高度收敛。
	wideWrappedH := wideTbl.Bounds.H
	if err := h.tester.Click("横向滚动"); err != nil {
		t.Fatalf("点击「横向滚动」失败：%v", err)
	}
	h.settle()

	tables = findTables()
	if len(tables) != 2 {
		t.Fatalf("切换横滚后应仍有 2 张表格，实际 %d", len(tables))
	}
	wideScroll := tables[1]
	// MyGo 1.0 的 AccessInfo.Bounds 是经 ScrollView 裁剪后的可见矩形，UnclippedBounds 报告裁剪前的真实溢出宽度。
	if wideScroll.UnclippedBounds.W <= narrowTbl.Bounds.W+20 {
		t.Fatalf("单行横滚态宽表未裁剪内容宽度应明显超出阅读栏：unclippedW=%.1f narrowW=%.1f", wideScroll.UnclippedBounds.W, narrowTbl.Bounds.W)
	}
	if wideScroll.Bounds.H >= wideWrappedH-10 {
		t.Fatalf("切入单行横滚态后表格高度应明显降低：wrapped=%.1f scroll=%.1f", wideWrappedH, wideScroll.Bounds.H)
	}
	wrapBtn, ok := h.tester.AccessByRole(ui.RoleButton, "自动换行")
	if !ok {
		t.Fatalf("单行横滚态下应提供「自动换行」切换按钮，画面上是 %q", h.tester.Texts())
	}
	if wrapBtn.Bounds.X+wrapBtn.Bounds.W > visibleRight+0.5 || wrapBtn.Bounds.X < visibleLeft {
		t.Fatalf("横滚态「自动换行」按钮越出表框：btn=%+v visibleX=[%.1f, %.1f]", wrapBtn.Bounds, visibleLeft, visibleRight)
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-wide-hover.png", h.tester)
	}

	// 4. 再切回自动换行后表宽收回栏宽且高度回增。
	if err := h.tester.Click("自动换行"); err != nil {
		t.Fatalf("点击「自动换行」切回失败：%v", err)
	}
	h.settle()
	tables = findTables()
	if len(tables) != 2 || tables[1].Bounds.H <= wideScroll.Bounds.H+10 {
		t.Fatalf("切回自动换行后宽表高度应回增：scrollH=%.1f tables=%+v", wideScroll.Bounds.H, tables)
	}
}

func TestChatTranscriptWrapsWithinNarrowColumnWithWideContent(t *testing.T) {
	screenshotMD := strings.Join([]string{
		"### 旁路：配置与状态",
		"",
		"| 数据 | 位置 | 更新方式 |",
		"| --- | --- | --- |",
		"| 会话 | `sessions/sessions.db` | 每次追加/节流更新，同步写 |",
		"| 偏好 | `preferences.json` | 内存拍快照 → `preferenceWrites` channel |",
		"| 模型凭据 | `magpie/credentials.json` | Magpie 写，`watchGateway` 每秒轮询热更新 |",
		"| 项目权限 | `<cwd>/.plume/config.json` | 每次发送前实时重读，只收紧不放宽 |",
		"",
		"### 四、几个值得注意的架构取舍",
		"",
		"- **单进程但没有共享可变状态**：Agent 在 goroutine 里跑，界面状态被严格约束在主线程，这样 `-race` 干净，代价是回调转发比较啰嗦。",
		"- **UI 是纯函数式重建**：`a.view(c *ui.Context)` 每帧根据 `app` 状态重画；需要跨帧保持的状态（如滚动、拖拽）显式存在 `AnimateTo`/`ScrollState` 里，而不是散在组件内部。",
		"",
		"需要我继续深入哪一块？比如工具执行与权限决策的完整矩阵、SQLite 的表结构与分叉/截断逻辑、或者多窗口同步方式。",
	}, "\n")
	tailPara := "需要我继续深入哪一块？比如工具执行与权限决策的完整矩阵、SQLite 的表结构与分叉/截断逻辑、或者多窗口同步方式。"

	assertTextWithinColumn := func(t *testing.T, h *harness, target string) ui.Rect {
		t.Helper()
		listRect := h.app.CurrentView().SelQuote.ListRect
		padLeft, padRight := kit.ChatColumnInsets(listRect.W, h.app.ChatMaxWidth())
		colRight := listRect.X + listRect.W - padRight
		colW := min(h.app.ChatMaxWidth(), listRect.W-padLeft-padRight)
		rect, ok := h.tester.Find(target)
		if !ok {
			t.Fatalf("找不到正文 %q", target)
		}
		if rect.X+rect.W > colRight+1.5 {
			t.Fatalf("正文向右溢出对话列：text=%+v colRight=%.1f listRect=%+v", rect, colRight, listRect)
		}
		if rect.W > colW+1.5 {
			t.Fatalf("正文宽度超出对话列可用宽：textW=%.1f colW=%.1f listRect=%+v", rect.W, colW, listRect)
		}
		return rect
	}

	findTable := func(t *testing.T, h *harness) ui.AccessInfo {
		t.Helper()
		for _, a := range h.tester.AccessAll() {
			if a.Role == ui.RoleTable {
				return a
			}
		}
		t.Fatalf("找不到 Markdown 表格节点")
		return ui.AccessInfo{}
	}

	// 1. 窄窗首次打开含中宽表格（availColW < naturalW <= maxW）的回复：
	// 正文严格在栏宽内折行，表格正常进入横向滚动并在悬停时显示「自动换行」按钮。
	t.Run("narrow_initial_medium_table", func(t *testing.T) {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		h.tester.Resize(840, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "窄窗中宽表格", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "介绍一下架构"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: screenshotMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载窄窗表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		paraRect := assertTextWithinColumn(t, h, tailPara)
		tbl := findTable(t, h)
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		scrollBtn, ok := h.tester.Find("横向滚动")
		if !ok {
			t.Fatalf("窄窗下超宽中宽表格悬停时应显示「横向滚动」按钮，tbl=%+v para=%+v", tbl.Bounds, paraRect)
		}
		if scrollBtn.X+scrollBtn.W > paraRect.X+paraRect.W+1 {
			t.Fatalf("「横向滚动」按钮超出可见表框右缘：btn=%+v paraRight=%.1f", scrollBtn, paraRect.X+paraRect.W)
		}
		if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
			saveTesterPNG(t, outDir, "narrow-chat-table-fixed.png", h.tester)
		}
	})

	// 2. 宽窗（不溢出）拖窄到 840（溢出）：正文和表格同步收窄，不卡死在非横滚态。
	t.Run("wide_to_narrow_medium_table", func(t *testing.T) {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "宽窗拖窄表格", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "介绍一下架构"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: screenshotMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载宽窗表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		h.tester.Resize(840, 760)
		h.settle()

		paraRect := assertTextWithinColumn(t, h, tailPara)
		tbl := findTable(t, h)
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		scrollBtn, ok := h.tester.Find("横向滚动")
		if !ok {
			t.Fatalf("从宽窗拖窄后表格应检测到超宽并悬停显示「横向滚动」按钮，tbl=%+v", tbl.Bounds)
		}
		if scrollBtn.X+scrollBtn.W > paraRect.X+paraRect.W+1 {
			t.Fatalf("拖窄后「横向滚动」按钮超出可见表框右缘：btn=%+v paraRight=%.1f", scrollBtn, paraRect.X+paraRect.W)
		}
	})

	// 3. 无表格、同消息含超长无断行标识符：后续普通段落不被撑宽到 maxW。
	t.Run("narrow_long_unbreakable_token", func(t *testing.T) {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		h.tester.Resize(840, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		longTokenMD := "超长标识符：`super_long_unbreakable_identifier_without_any_slash_or_space_1234567890_abcdefghijklmnopqrstuvwxyz_ABCDEFGHIJKLMNOPQRSTUVWXYZ`\n\n" + tailPara
		s := seedTestSession(t, h, "窄窗超长无断行词", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "发个长 token"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: longTokenMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载长词会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		assertTextWithinColumn(t, h, tailPara)
	})

	// 4. 宽屏模式关闭（1120 -> 864）时 buildUnifiedFrame 自动补帧，位于两档之间的表格直接切入横向滚动。
	t.Run("widechat_toggle_refreshes_table_overflow", func(t *testing.T) {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		h.app.Prefs.SetWideChat(true)
		h.tester.Resize(1450, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		wideBetweenMD := strings.Join([]string{
			"| 列一 | 列二 | 列三 | 列四 |",
			"| --- | --- | --- | --- |",
			"| 项目架构核心模块 | `internal/agent/agent.go` | 这里是一段长度约九百像素左右的表格单元格说明文字用于触发宽窄切换 | 额外状态字段说明 |",
		}, "\n")
		s := seedTestSession(t, h, "宽屏切回标准档", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "展示表格"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: wideBetweenMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载宽屏表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		h.app.Prefs.SetWideChat(false)
		h.notifyAll()
		h.settle()

		tbl := findTable(t, h)
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		if _, ok := h.tester.Find("横向滚动"); !ok {
			t.Fatalf("关闭宽屏后介于 864~1120 的表格应检测到超宽并悬停弹出「横向滚动」按钮，tbl=%+v", tbl.Bounds)
		}
		if err := h.tester.Click("横向滚动"); err != nil {
			t.Fatalf("点击「横向滚动」切入单行横滚失败：%v", err)
		}
		h.settle()
		firstCol, ok1 := h.tester.Find("列一")
		lastCol, ok2 := h.tester.Find("列四")
		if !ok1 || !ok2 {
			t.Fatalf("未找到表格首末列表头：ok1=%v ok2=%v", ok1, ok2)
		}
		if contentW := (lastCol.X + lastCol.W) - firstCol.X; contentW <= kit.ContentMaxWidth {
			t.Fatalf("切入单行横滚后表格应保留自然宽：contentW=%.1f (visibleW=%.1f)", contentW, tbl.Bounds.W)
		}
	})
}
