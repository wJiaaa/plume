// 工具调用语义化短语格式化（formatToolCallLabel）与可折叠工具组卡片渲染（buildToolGroup）。
package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func formatToolCallLabel(tc *toolCallEntry, running bool, cwd string) toolCallLabel {
	raw := tc.effectiveInput()
	strField := func(k string) string {
		if v := extractToolJSONString(raw, k); v != "" {
			return v
		}
		return extractStreamedJSONString(tc.partialInput, k)
	}

	switch tc.name {
	case "read":
		fp := relativeDisplayPath(cwd, strField("path"))
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在查看文件"}
			}
			return toolCallLabel{verb: "查看文件"}
		}
		verb := "查看"
		if running {
			verb = "正在查看"
		}
		var note string
		if offset, ok := extractToolJSONInt(raw, "offset"); ok && offset > 0 {
			if limit, ok2 := extractToolJSONInt(raw, "limit"); ok2 && limit > 0 {
				note = fmt.Sprintf("(%d–%d)", offset, offset+limit-1)
			} else {
				note = fmt.Sprintf("(%d–)", offset)
			}
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "write":
		fp := strField("path")
		if fp != "" {
			fp = filepath.Base(fp)
		}
		var note string
		if tc.pending && !tc.done {
			if lines := countStreamedContentLines(tc.partialInput); lines > 0 {
				note = fmt.Sprintf("已写 %d 行", lines)
			}
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在新建文件", note: note}
			}
			return toolCallLabel{verb: "新建文件", note: note}
		}
		verb := "新建"
		if running {
			verb = "正在新建"
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "edit":
		fp := strField("path")
		if fp != "" {
			fp = filepath.Base(fp)
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在修改文件"}
			}
			return toolCallLabel{verb: "修改文件"}
		}
		verb := "修改"
		if running {
			verb = "正在修改"
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "ls":
		fp := relativeDisplayPath(cwd, strField("path"))
		if fp == "" {
			// 参数还在写且尚未收到目录时，不先猜成 ./（对齐 call-words.ts locationOf）。
			if tc.pending && !tc.done {
				return toolCallLabel{verb: "正在浏览目录"}
			}
			fp = "./"
		} else if !strings.HasSuffix(fp, "/") {
			fp += "/"
		}
		verb := "浏览"
		if running {
			verb = "正在浏览"
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "glob":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼动作前缀。
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(strField("pattern"))
		if pat == "" {
			if running {
				return toolCallLabel{verb: "正在查找文件"}
			}
			return toolCallLabel{verb: "查找文件"}
		}
		verb := "查找"
		if running {
			verb = "正在查找"
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "grep":
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(strField("pattern"))
		if pat == "" {
			if running {
				return toolCallLabel{verb: "正在搜索内容"}
			}
			return toolCallLabel{verb: "搜索内容"}
		}
		verb := "搜索"
		if running {
			verb = "正在搜索"
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "bash":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼「运行 / 正在运行」前缀。
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		sub := ""
		if len(raw) > 0 {
			sub = summarizeToolInput("bash", raw)
		} else if cmd := strings.TrimSpace(strField("command")); cmd != "" {
			if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
				cmd = cmd[:idx] + " …"
			}
			if r := []rune(cmd); len(r) > 60 {
				cmd = string(r[:60]) + "…"
			}
			sub = cmd
		}
		if sub == "" {
			if running {
				return toolCallLabel{verb: "正在运行命令"}
			}
			return toolCallLabel{verb: "运行命令"}
		}
		verb := "运行"
		if running {
			verb = "正在运行"
		}
		return toolCallLabel{verb: verb, subject: sub}
	default:
		verb := toolDisplayName(tc.name)
		if running {
			verb = "正在" + verb
		}
		return toolCallLabel{verb: verb, subject: summarizeToolInput(tc.name, raw)}
	}
}

func (l toolCallLabel) plainText() string {
	var parts []string
	if l.verb != "" {
		parts = append(parts, l.verb)
	}
	if l.subject != "" {
		parts = append(parts, l.subject)
	}
	if l.note != "" {
		parts = append(parts, l.note)
	}
	return strings.Join(parts, " ")
}

// buildToolGroup 对齐旧 Plume ToolGroup.tsx：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought。
func (a *app) buildToolGroup(c *ui.Context, view *sessionView, groupKey string, members []toolGroupMember, p palette) {
	if len(members) == 0 {
		return
	}
	cwd := a.currentSessionCWD()
	var calls []*toolCallEntry
	var tailLiveThink *chatMessage
	completedThoughts := 0
	for _, mb := range members {
		if mb.call != nil {
			if isUnclassifiedPendingTool(mb.call) {
				continue
			}
			calls = append(calls, mb.call)
		} else if mb.thinkingMsg != nil {
			if mb.thinkingLive {
				tailLiveThink = mb.thinkingMsg
			} else {
				completedThoughts++
			}
		}
	}
	if len(calls) == 0 {
		if tailLiveThink != nil {
			a.buildThinkingBlock(c, view, tailLiveThink, true, p)
		}
		return
	}

	runningCount, failedCount, stoppedCount, deniedCount := 0, 0, 0, 0
	totalAdded, totalRemoved := 0, 0
	for _, tc := range calls {
		if !tc.done {
			runningCount++
		}
		switch {
		case tc.status == "stopped":
			stoppedCount++
		case tc.status == "denied":
			deniedCount++
		case tc.isRealFailure():
			failedCount++
		}
		totalAdded += tc.diffAdded
		totalRemoved += tc.diffRemoved
	}
	isLive := runningCount > 0 || tailLiveThink != nil
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	expandable := !single || !calls[0].pending || calls[0].done
	open := expandable && view.isGroupOpen(groupKey)
	if single && expandable && calls[0].expanded {
		open = true
	}

	// 只有一次调用时标题说它；跑着的这一段前面挂着推理也还是说它，跑完才收成总的那一句（对齐 ToolGroup.tsx want）。
	showOne := single || (isLive && len(calls) == 1)
	var headlinePlain string
	var singleLbl toolCallLabel
	if showOne {
		singleLbl = formatToolCallLabel(calls[0], !calls[0].done, cwd)
		headlinePlain = singleLbl.plainText()
	} else {
		thoughtFirst := members[0].thinkingMsg != nil
		headlinePlain = toolGroupHeadlineWithThoughts(calls, completedThoughts, thoughtFirst)
	}

	reduced := a.reduceMotion(c)
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	if isLive {
		// 一轮还在跑时新出现的工具组淡入（对齐旧 Plume useArrival 的 tool-fade-in，300ms --plume-e-out）；
		// 翻回历史、打开会话时已经在的组原样出现。
		animateArrivalFade(c, wrap, plumeDurationSlow, easePlumeOut, reduced)
	}
	shownHeadline := headlinePlain
	if isLive && !single {
		shownHeadline = plumeHeldKey(c, wrap, "grp-headline", headlinePlain, 650*time.Millisecond, reduced)
	}

	wrap.Children(func() {
		// 标题行：按字宽贴紧、无框无底色，悬停或展开文字深一档（对齐 .tool-group-head）。
		hdr := ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
			Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable)
		if expandable {
			hdr.Cursor(ui.CursorPointer)
		}

		baseFg := p.inkMuted
		if (expandable && hdr.Hovered()) || open {
			baseFg = p.ink
		}
		p.hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				if single {
					iconCol := p.inkFaint
					if calls[0].isRealFailure() {
						iconCol = p.danger
					} else if (expandable && hdr.Hovered()) || open || isLive {
						iconCol = baseFg
					}
					ui.Icon(c, toolSemanticIcon(calls[0].name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				if isLive {
					if single {
						plumeGlideText(c, shownHeadline, 13.5, p.inkMuted, p.ink, reduced)
					} else {
						plumeSwapText(c, "grp-swap-"+groupKey, shownHeadline, 13.5, p.inkMuted, p.ink, true, reduced)
					}
				} else if single {
					a.renderToolLabelWords(c, singleLbl, baseFg, p.ink, p.inkFaint, 13.5)
				} else {
					ui.Text(c, shownHeadline).FontSize(13.5).TextColor(baseFg).SingleLine().Shrink(1).MinWidth(0)
				}

				// 末尾若有正在写的思考，在组标题后紧接 LiveThought 提示。
				if tailLiveThink != nil && runningCount == 0 {
					var elapsed time.Duration
					if !tailLiveThink.thinkingStartedAt.IsZero() {
						elapsed = max(time.Duration(0), c.Now().Sub(tailLiveThink.thinkingStartedAt))
						c.After(250 * time.Millisecond)
					}
					word := liveThinkingWord(elapsed)
					ui.Box(c).Size(2, 2).Radius(1).Background(p.inkFaint.Alpha(0.45)).Shrink(0)
					plumeRollText(c, "grp-think-"+groupKey, word, 12.5, p.inkFaint, p.ink, true, reduced)
					if elapsed >= time.Second {
						ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				}

				if !isLive {
					statusMark := ""
					if failedCount > 0 {
						statusMark = "failed"
					} else if single {
						statusMark = calls[0].status
					} else if stoppedCount > 0 && stoppedCount == len(calls) {
						statusMark = "stopped"
					} else if deniedCount > 0 && deniedCount == len(calls) {
						statusMark = "denied"
					}
					a.renderToolMarks(c, statusMark, totalAdded, totalRemoved, p)
				}

				if expandable {
					rotatingChevron(c, open, 12, baseFg.Alpha(0.80), 0.25, reduced)
				}
			})
		})
		// 卡片上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var cardShown float32
		if expandable {
			hdr.OnClick(func() {
				next := !open
				shrinking := float32(0)
				if !next {
					shrinking = cardShown
				}
				view.holdTranscript(c.Now(), shrinking)
				view.setGroupOpen(groupKey, next)
				if single {
					calls[0].expanded = next
				}
			})
		}

		// 展开后才出现带框卡片（.tool-group-card），高度随 Collapse 长出、收回。
		if expandable {
			cardShown = plumeCollapse(c, "toolgrp-body-"+groupKey, open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					card := ui.Column(c.Key("toolgrp-card-"+groupKey)).FillWidth().Radius(p.rCard).
						Border(1, p.line).Clip()
					card.Children(func() {
						if single {
							ui.Box(c).FillWidth().Padding(8).Children(func() {
								a.buildToolCallDetail(c, groupKey+"-single", calls[0], cwd, p)
							})
							return
						}
						// 卡片打开时已经有几行：之后在跑的这一轮里新来的行才淡入（对齐旧 Plume useArrival）。
						rowsAtOpen := ui.Local(card, "rows-at-open", func() int { return -1 })
						rowIdx := 0
						for _, mb := range members {
							isCall := mb.call != nil && !isUnclassifiedPendingTool(mb.call)
							isThought := mb.call == nil && mb.thinkingMsg != nil
							if !isCall && !isThought {
								continue
							}
							idx := rowIdx
							rowIdx++
							rowWrap := ui.Box(c.Key(fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
							if isLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen {
								animateArrivalFade(c, rowWrap, plumeDurationSlow, easePlumeOut, reduced)
							}
							rowWrap.Children(func() {
								if isCall {
									a.buildToolCallRow(c, view, groupKey, idx, mb.call, cwd, p)
								} else {
									a.buildInlineGroupThought(c, view, groupKey, idx, mb.thinkingMsg, mb.thinkingLive, p)
								}
							})
						}
						*rowsAtOpen = max(*rowsAtOpen, rowIdx)
					})
				})
			})
		}
	})
}
