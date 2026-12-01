// Markdown 渲染选项装配（链接/文件芯片点击与悬停）及可执行代码块头部渲染。
package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, cwd string, msgID int) {
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, msgID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !isPlausibleFileCode(code) {
			return "", false
		}
		ref := a.parseWorkspaceFileRef(cwd, code)
		if !ref.ok {
			return "", false
		}
		return encodeFileLinkDest(ref.absPath, ref.line), true
	}
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		ref := a.parseWorkspaceFileRef(cwd, dest)
		if !ref.ok {
			return markdown.InlineObject{}, false
		}
		ic, col := fileKindSVGAndColor(filepath.Ext(ref.absPath), p)
		if ref.isDir {
			// 旧 Plume 文件签里文件夹的配色（fileIcon.tsx 的 DIRECTORY）。
			ic, col = iconFolder, ui.Hex("#6f8ab0").MixOklab(ui.Hex("#93aed6"), p.darkMix)
		}
		iconDim := max(float32(11), size*0.92)
		return markdown.InlineObject{
			Width:  iconDim + 3,
			Height: iconDim * 0.84,
			Depth:  iconDim * 0.16,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				box := ui.Rect{
					X: r.X,
					Y: r.Y + (r.H-iconDim)/2,
					W: iconDim,
					H: iconDim,
				}
				painter.Icon(ic, box, col)
			},
		}, true
	}
	opts.OnLink = func(dest string) {
		if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
			// 文件面板读不了文件夹；和旧 Plume 一样交给系统文件管理器打开。
			if ref.isDir {
				_ = mygo.Shell.OpenPath(ref.absPath)
				return
			}
			a.openFilePreviewAtLine(c, ref.absPath, ref.line)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			_ = mygo.Shell.OpenExternal(dest)
		}
	}
	// 文件签悬停时显示相对路径（对齐旧 Plume MarkdownLink 的 FileLink 路径提示）。
	opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
		ref := a.parseWorkspaceFileRef(cwd, dest)
		if !ref.ok {
			return nil
		}
		shown := formatPathWithLine(ref.relPath, ref.line, ref.endLine)
		return func(tip ui.Element) {
			applyTooltipLook(c, tip)
			tip.Children(func() { ui.Text(c, shown) })
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
			relText := formatPathWithLine(ref.relPath, ref.line, ref.endLine)
			absText := formatPathWithLine(ref.absPath, ref.line, ref.endLine)
			if ref.isDir {
				if m.Item("打开").Chosen() {
					_ = mygo.Shell.OpenPath(ref.absPath)
				}
			} else {
				if m.Item("在文件面板中打开").Chosen() {
					a.openFilePreviewAtLine(c, ref.absPath, ref.line)
				}
				if m.Item("在默认应用中打开").Chosen() {
					_ = mygo.Shell.OpenPath(ref.absPath)
				}
			}
			if m.Item("在访达中显示").Chosen() {
				mygo.Shell.ShowItemInFolder(ref.absPath)
			}
			m.Separator()
			if m.Item("复制相对路径").Chosen() {
				mygo.Clipboard.WriteText(relText)
			}
			if m.Item("复制绝对路径").Chosen() {
				mygo.Clipboard.WriteText(absText)
			}
			m.Separator()
			m.EditItems()
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			if m.Item("在浏览器中打开").Chosen() {
				_ = mygo.Shell.OpenExternal(dest)
			}
			if m.Item("复制链接").Chosen() {
				mygo.Clipboard.WriteText(dest)
			}
			m.Separator()
		}
		m.EditItems()
	}
	opts.LoadImage = func(rawURL string) (ui.ImageSource, error) {
		if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") || strings.HasPrefix(rawURL, "data:") {
			return nil, os.ErrNotExist
		}
		path := rawURL
		if strings.HasPrefix(path, "file://") {
			path = strings.TrimPrefix(path, "file://")
			if unesc, err := url.PathUnescape(path); err == nil {
				path = unesc
			}
		}
		if !filepath.IsAbs(path) {
			if cwd == "" {
				return nil, os.ErrNotExist
			}
			path = filepath.Join(cwd, filepath.FromSlash(path))
		}
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			return ui.ParseSVG(data)
		}
		return ui.DecodeBitmap(data)
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		if d.Block(i).Kind != parser.Table {
			return false
		}
		a.buildMarkdownTable(c, d, i, p, msgID)
		return true
	}
}

func isRunnableShellLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "bash", "sh", "zsh", "shell", "console", "terminal":
		return true
	default:
		return false
	}
}

// buildCodeBlock 对齐 Plume .markdown-code：没有标题栏、默认自动换行、流式未闭合也允许复制；
// 右上角提供复制按钮，可执行 shell 代码块在复制左侧增加「在终端运行」▶ 按钮。
func (a *app) buildCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p palette, msgID int) {
	th := a.replyMarkdownTheme(p)
	bodySize := a.prefs.fontSizeValue()
	codeSize := a.prefs.codeFontSizeValue()
	copyKey := fmt.Sprintf("%d:%d", msgID, b.Index)
	runnable := isRunnableShellLang(b.Language) && cleanShellCommand(b.Code()) != ""

	box := ui.Row(c).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Start).Margin(3, 0).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().
		// mygo 的代码体顶上只留 0.25em，补到上下各 12px。
		Padding(12-0.25*bodySize, 0, 0, 0)
	box.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).FontSize(codeSize).Children(func() {
			b.Body(c)
		})

		// 按钮与第一行代码居中对齐。
		topPad := max(float32(0), 10.5-(12-0.25*bodySize))
		ui.Row(c).Shrink(0).Padding(topPad, 8, 0, 4).Gap(2).AlignItems(ui.Center).Children(func() {
			if runnable {
				runBtn := ui.ButtonBase(c.Key("code-run-"+copyKey)).Size(24, 24).Radius(p.rSM).Center().
					Cursor(ui.CursorPointer).Label("在终端运行").Tooltip("在终端运行").Disabled(b.Open)
				p.hover(runBtn)
				if runBtn.Hovered() && !b.Open {
					runBtn.Background(p.ink.Alpha(0.08))
				}
				runBtn.Children(func() {
					ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.ink.Alpha(0.70))
				})
				if runBtn.Clicked() && !b.Open {
					a.runCommandInTerminal(c, b.Code())
				}
			}

			copyIconButton(c, p, copyButtonSpec{
				key:      "code-copy-" + copyKey,
				label:    "复制代码",
				text:     b.Code(),
				size:     24,
				iconSize: 13.5,
				radius:   p.rSM,
				hoverBg:  p.ink.Alpha(0.08),
				idleFg:   p.ink.Alpha(0.65),
			})
		})
	})
}
