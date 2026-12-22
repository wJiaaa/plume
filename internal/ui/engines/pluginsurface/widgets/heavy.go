// heavy.go 实现 3 类重型宿主内置原生控件渲染：语法高亮代码块（code_view）、多文件差异对比器（diff_view）与富文本输入框（rich_input）。
package widgets

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildCodeView 渲染只读语法高亮代码块，复用 molecules/codeview.CodeBox 的 Satin 外框、复制按钮与原地展开能力。
func BuildCodeView(key string, initNode uischema.Node, nodeFn func() uischema.Node) {
	if initNode.CodeView == nil {
		return
	}
	pal := theme.Reader()
	specMemo := ui.NewMemo(func() uischema.CodeViewSpec {
		if cv := nodeFn().CodeView; cv != nil {
			return *cv
		}
		return uischema.CodeViewSpec{}
	})
	ui.DynamicOn(specMemo.Get, func(cv uischema.CodeViewSpec) {
		cur := pal.Peek()
		lang := strings.ToLower(strings.TrimSpace(cv.Language))
		title := strings.TrimSpace(cv.Title)
		if title == "" && lang != "" {
			title = strings.ToUpper(lang)
		}
		isShell := lang == "sh" || lang == "bash" || lang == "zsh" || lang == "shell"
		isJSON := lang == "json" || lang == "jsonc"
		box := codeview.CodeBox(codeview.CodeBoxSpec{
			Key:       key,
			Title:     title,
			Raw:       cv.Code,
			Language:  lang,
			IsShell:   isShell,
			IsJSON:    isJSON,
			MaxHeight: float32(cv.MaxHeight),
			CodeTheme: codetheme.SyntaxColors(cur, cur.CodeBg, "", ""),
		})
		box.Tooltip(func() string { return nodeFn().Tooltip })
	})
}

type diffDraftAnchor struct {
	active bool
	file   string
	side   string
	line   int
}

type diffToolbarState struct {
	fileCountText  string
	totalAdded     int
	totalRem       int
	anyExpanded    bool
	wrap           bool
	expandAllTip   string
	collapseAllTip string
	unifiedLabel   string
	splitLabel     string
	wrapTip        string
}

type diffFileItemState struct {
	open      bool
	split     bool
	wrap      bool
	copyTip   string
	copiedTip string
}

// BuildDiffView 渲染宿主内置多文件差异对比器：复用 diffstream 与 MyGo editor.DiffView，
// Unified/Split 切换、自动换行、文件折叠与行级批注草稿全在宿主本地零 RPC 执行，仅保存批注时派发 LineActionID。
func BuildDiffView(key string, initNode uischema.Node, nodeFn func() uischema.Node, host RenderHost) {
	if initNode.DiffView == nil {
		return
	}
	pal := theme.Reader()
	initSpec := initNode.DiffView
	splitSig := ui.NewSignal(initSpec.EffectiveMode() == "split")
	wrapSig := ui.NewSignal(false)
	collapsed := make(map[string]bool)
	collapsedRev := ui.NewSignal(uint64(0))
	draftAnchor := ui.NewSignal(diffDraftAnchor{})
	draftText := ui.NewSignal("")

	filesMemo := ui.NewMemoFunc(func() []uischema.DiffFileSpec {
		if dv := nodeFn().DiffView; dv != nil {
			return dv.Files
		}
		return nil
	}, diffFilesEqual)

	filePathsMemo := ui.NewMemoFunc(func() []string {
		files := filesMemo.Get()
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = f.Path
		}
		return out
	}, slices.Equal)

	toolbarMemo := ui.NewMemo(func() diffToolbarState {
		_ = collapsedRev.Get()
		files := filesMemo.Get()
		added, rem := 0, 0
		anyOpen := false
		for _, f := range files {
			a, d := resolveDiffCounts(f)
			added += a
			rem += d
			if !collapsed[f.Path] {
				anyOpen = true
			}
		}
		return diffToolbarState{
			fileCountText:  host.ResolveText(TextDiffFileCount, strconv.Itoa(len(files))),
			totalAdded:     added,
			totalRem:       rem,
			anyExpanded:    anyOpen,
			wrap:           wrapSig.Get(),
			expandAllTip:   host.ResolveText(TextDiffExpandAll, ""),
			collapseAllTip: host.ResolveText(TextDiffCollapseAll, ""),
			unifiedLabel:   host.ResolveText(TextDiffUnified, ""),
			splitLabel:     host.ResolveText(TextDiffSplit, ""),
			wrapTip:        host.ResolveText(TextDiffWrap, ""),
		}
	})

	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Show(func() bool { return len(filesMemo.Get()) == 0 }, func() {
			emptyFn := func() string {
				if initSpec.EmptyText != "" {
					return initSpec.EmptyText
				}
				return host.ResolveText(TextEmptyDiff, "")
			}
			ui.Box().Key(key+"-empty").Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(emptyFn).Style(s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
			})
		}, func() {
			ui.DynamicOn(toolbarMemo.Get, func(tb diffToolbarState) {
				diffstream.Toolbar(diffstream.ToolbarSpec{
					Key:            key + "-tb",
					FileCountText:  tb.fileCountText,
					TotalAdded:     tb.totalAdded,
					TotalRemoved:   tb.totalRem,
					AnyExpanded:    tb.anyExpanded,
					CanSplit:       true,
					Split:          splitSig.Get,
					Wrap:           tb.wrap,
					ExpandAllTip:   tb.expandAllTip,
					CollapseAllTip: tb.collapseAllTip,
					UnifiedLabel:   tb.unifiedLabel,
					SplitLabel:     tb.splitLabel,
					WrapTip:        tb.wrapTip,
					OnToggleAll: func() {
						files := filesMemo.Peek()
						collapseAll := tb.anyExpanded
						for _, f := range files {
							collapsed[f.Path] = collapseAll
						}
						collapsedRev.Set(collapsedRev.Peek() + 1)
					},
					OnSplitChange: func(split bool) {
						if splitSig.Peek() != split {
							splitSig.Set(split)
						}
					},
					OnWrapToggle: func() {
						wrapSig.Set(!wrapSig.Peek())
					},
				})
			})

			ui.For(filePathsMemo, func(p string) string { return p }, func(path string) {
				fileStateMemo := ui.NewMemo(func() diffFileItemState {
					_ = collapsedRev.Get()
					return diffFileItemState{
						open:      !collapsed[path],
						split:     splitSig.Get(),
						wrap:      wrapSig.Get(),
						copyTip:   host.ResolveText(TextDiffCopyPath, ""),
						copiedTip: host.ResolveText(TextDiffCopied, ""),
					}
				})
				ui.DynamicOn(fileStateMemo.Get, func(st diffFileItemState) {
					f, ok := findDiffFile(filesMemo.Peek(), path)
					if !ok {
						return
					}
					isOpen := st.open
					isSplit := st.split
					isWrap := st.wrap
					added, rem := resolveDiffCounts(f)
					lineActID := ""
					if dv := ui.Untrack(func() *uischema.DiffViewSpec { return nodeFn().DiffView }); dv != nil {
						lineActID = dv.LineActionID
					}

					var extraActions func()
					if lineActID != "" && host.DispatchPayloadAction != nil {
						extraActions = func() {
							action.Button(action.ButtonSpec{
								Key:   key + "-addnote-" + path,
								Label: func() string { return host.ResolveText(TextDiffAnnotate, "") },
								Tone:  action.ToneGhost,
								Size:  action.SizeXS,
								OnClick: func() {
									if collapsed[path] {
										collapsed[path] = false
										collapsedRev.Set(collapsedRev.Peek() + 1)
									}
									draftText.Set("")
									draftAnchor.Set(diffDraftAnchor{active: true, file: path, side: "new", line: 1})
								},
							})
						}
					}

					diffstream.FileItem(diffstream.FileItemSpec{
						Key:          key + "-file-" + path,
						Path:         f.Path,
						Icon:         icons.FileCode,
						Added:        added,
						Removed:      rem,
						StatusBadge:  diffStatusBadge(f.Status),
						Deleted:      f.Status == "deleted",
						Open:         isOpen,
						ShowDir:      true,
						CopyTip:      st.copyTip,
						CopiedTip:    st.copiedTip,
						ExtraActions: extraActions,
						OnToggle: func() {
							collapsed[path] = !collapsed[path]
							collapsedRev.Set(collapsedRev.Peek() + 1)
						},
						Body: func() {
							renderDiffFileBody(key, f, isSplit, isWrap, lineActID, draftAnchor, draftText, host)
						},
					})
				})
			})
		})
	})
}

func renderDiffFileBody(
	key string,
	f uischema.DiffFileSpec,
	isSplit, isWrap bool,
	lineActID string,
	draftAnchor *ui.Signal[diffDraftAnchor],
	draftText *ui.Signal[string],
	host RenderHost,
) {
	pal := theme.Reader()
	oldText, newText := f.OldText, f.NewText
	if oldText == "" && newText == "" && f.Patch != "" {
		oldText, newText = diffstream.ParseUnifiedPatch(f.Patch)
	}
	ds := diffstream.BuildEditorDiffState(f.Path, oldText, newText)
	if ds != nil {
		if isSplit {
			ds.Layout = editor.DiffSplit
		} else {
			ds.Layout = editor.DiffUnified
		}
		ds.Wrap = isWrap
		cur := pal.Peek()
		ds.Theme = codetheme.SyntaxColors(cur, cur.CodeBg, "", "")
		if lineActID != "" && host.DispatchPayloadAction != nil {
			ds.LineSelection = true
			openLine := func(rng editor.DiffLineRange) {
				side := "new"
				if rng.Side == editor.DiffOld {
					side = "old"
				}
				lineNum := max(1, min(rng.Start, rng.End)+1)
				draftText.Set("")
				draftAnchor.Set(diffDraftAnchor{active: true, file: f.Path, side: side, line: lineNum})
			}
			ds.OnLineSelection = openLine
			ds.OnGutterButton = openLine
		}
		if len(f.Annotations) > 0 {
			anns := make([]editor.DiffAnnotation, len(f.Annotations))
			for i, ann := range f.Annotations {
				side := editor.DiffNew
				if ann.Side == "old" {
					side = editor.DiffOld
				}
				lines := max(1, strings.Count(ann.Text, "\n")+1)
				anns[i] = editor.DiffAnnotation{
					Side:   side,
					Line:   max(0, ann.Line-1),
					Height: float32(46 + lines*19),
					Key:    i,
				}
			}
			ds.Annotations = anns
			ds.RenderAnnotation = func(ann editor.DiffAnnotation) {
				idx, ok := ann.Key.(int)
				if !ok || idx < 0 || idx >= len(f.Annotations) {
					return
				}
				item := f.Annotations[idx]
				diffstream.CommentCard(diffstream.CommentCardSpec{
					Key:        fmt.Sprintf("%s-ann-%s-%d", key, f.Path, idx),
					RangeLabel: fmt.Sprintf("L%d", item.Line),
					Body:       item.Text,
				})
			}
		}
		// 因为 editor.DiffView 仅在挂载期按 Layout 创建双侧/单侧视图，外层已按 split/wrap 重建此处即可直接渲染。
		editor.DiffView(ds).Key(fmt.Sprintf("%s-ed-%s-%t-%t", key, f.Path, isSplit, isWrap)).Style(s.Width(s.Fill))
	}

	if lineActID != "" && host.DispatchPayloadAction != nil {
		showComposer := func() bool {
			a := draftAnchor.Get()
			return a.active && a.file == f.Path
		}
		ui.Show(showComposer, func() {
			anchor := ui.Untrack(draftAnchor.Get)
			composerTexts := ui.NewMemo(func() [3]string {
				return [3]string{
					host.ResolveText(TextDiffCommentPlaceholder, ""),
					host.ResolveText(TextCancel, ""),
					host.ResolveText(TextDiffCommentSave, ""),
				}
			})
			ui.DynamicOn(composerTexts.Get, func(lbl [3]string) {
				diffstream.CommentComposer(diffstream.CommentComposerSpec{
					Key:         key + "-composer-" + f.Path,
					RangeLabel:  fmt.Sprintf("%s L%d", anchor.side, anchor.line),
					Draft:       draftText,
					Placeholder: lbl[0],
					CancelLabel: lbl[1],
					SaveLabel:   lbl[2],
					OnCancel: func() {
						draftAnchor.Set(diffDraftAnchor{})
						draftText.Set("")
					},
					OnSave: func() {
						body := strings.TrimSpace(draftText.Peek())
						curAnchor := draftAnchor.Peek()
						if body == "" || !curAnchor.active {
							return
						}
						host.DispatchPayloadAction(lineActID, map[string]string{
							uischema.DiffFieldFile:    curAnchor.file,
							uischema.DiffFieldSide:    curAnchor.side,
							uischema.DiffFieldLine:    strconv.Itoa(curAnchor.line),
							uischema.DiffFieldComment: body,
						})
						draftAnchor.Set(diffDraftAnchor{})
						draftText.Set("")
					},
				})
			})
		})
	}
}

func resolveDiffCounts(f uischema.DiffFileSpec) (added, removed int) {
	if f.Added > 0 || f.Removed > 0 {
		return f.Added, f.Removed
	}
	if f.Patch == "" {
		return 0, 0
	}
	for _, line := range strings.Split(f.Patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			removed++
		}
	}
	return added, removed
}

func diffStatusBadge(status string) string {
	switch status {
	case "added":
		return "A"
	case "deleted":
		return "D"
	case "renamed":
		return "R"
	case "modified":
		return "M"
	default:
		return ""
	}
}

func findDiffFile(files []uischema.DiffFileSpec, path string) (uischema.DiffFileSpec, bool) {
	for i := range files {
		if files[i].Path == path {
			return files[i], true
		}
	}
	return uischema.DiffFileSpec{}, false
}

func diffFilesEqual(a, b []uischema.DiffFileSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path != b[i].Path || a[i].Status != b[i].Status || a[i].Patch != b[i].Patch ||
			a[i].OldText != b[i].OldText || a[i].NewText != b[i].NewText ||
			a[i].Language != b[i].Language || a[i].Added != b[i].Added || a[i].Removed != b[i].Removed ||
			!slices.Equal(a[i].Annotations, b[i].Annotations) {
			return false
		}
	}
	return true
}

// BuildRichInput 渲染宿主内置原生富文本输入作曲器：复用 engines/richinput/composer.View，
// 草稿输入与 IME 预编辑全在宿主本地零 RPC 处理，仅点击发送或停止时派发对应动作。
func BuildRichInput(key string, initNode uischema.Node, nodeFn func() uischema.Node, host RenderHost) {
	if initNode.RichInput == nil {
		return
	}
	initSpec := initNode.RichInput
	draftSig := ui.NewSignal(initSpec.Value)
	lastPublished := initSpec.Value
	firstWatch := true
	ui.Watch(func() string {
		if ri := nodeFn().RichInput; ri != nil {
			return ri.Value
		}
		return ""
	}, func(nextVal, _ string) {
		if firstWatch {
			firstWatch = false
			return
		}
		if nextVal != lastPublished {
			lastPublished = nextVal
			draftSig.Set(nextVal)
		}
	})

	specOf := func() uischema.RichInputSpec {
		if ri := nodeFn().RichInput; ri != nil {
			return *ri
		}
		return uischema.RichInputSpec{}
	}
	disabledFn := func() bool {
		return hostDisabled(host) || specOf().Disabled
	}

	composer.View(composer.Spec{
		Key:   key + "-" + initSpec.ID,
		Value: draftSig,
		Label: func() string {
			if lbl := specOf().Label; lbl != "" {
				return lbl
			}
			return initSpec.ID
		},
		Placeholder: func() string { return specOf().Placeholder },
		MaxLines:    initSpec.MaxLines,
		CanSend: func() bool {
			return !disabledFn() && strings.TrimSpace(draftSig.Get()) != ""
		},
		Running: func() bool { return specOf().Running },
		SendLabel: func() string {
			if lbl := specOf().SendLabel; lbl != "" {
				return lbl
			}
			return host.ResolveText(TextSend, "")
		},
		StopLabel: func() string {
			if lbl := specOf().StopLabel; lbl != "" {
				return lbl
			}
			return host.ResolveText(TextStop, "")
		},
		OnSend: func() {
			if ui.Untrack(disabledFn) || host.DispatchPayloadAction == nil {
				return
			}
			text := strings.TrimSpace(draftSig.Peek())
			if text == "" {
				return
			}
			actID := ui.Untrack(func() string { return specOf().SubmitActionID })
			if actID == "" {
				return
			}
			host.DispatchPayloadAction(actID, map[string]string{uischema.RichInputFieldText: text})
			draftSig.Set("")
		},
		OnStop: func() {
			if ui.Untrack(disabledFn) || host.DispatchPayloadAction == nil {
				return
			}
			stopID := ui.Untrack(func() string { return specOf().StopActionID })
			if stopID == "" {
				return
			}
			host.DispatchPayloadAction(stopID, nil)
		},
	})
}
