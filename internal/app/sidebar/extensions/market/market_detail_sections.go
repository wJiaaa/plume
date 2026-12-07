// market_detail_sections.go 承载详情页的安全本地 README 相对图片加载器、「试试这样问」快捷提示词区与 Markdown 正文区。
package market

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"

	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SafeReadmeImageLoader 构造受控的本地插件 README 相对路径图片加载器：
// 严格经 coremarket.ResolveSafeReadmeImage 校验路径边界、禁止软链、限制格式与 5MiB 上限后解码为原生图像。
func SafeReadmeImageLoader(pluginDir string) func(rawURL string) (ui.ImageSource, error) {
	dir := strings.TrimSpace(pluginDir)
	if dir == "" {
		return nil
	}
	return func(rawURL string) (ui.ImageSource, error) {
		rel := strings.TrimSpace(rawURL)
		if rel == "" || strings.Contains(rel, "://") || strings.HasPrefix(rel, "data:") {
			return nil, os.ErrNotExist
		}
		if idx := strings.IndexAny(rel, "?#"); idx >= 0 {
			rel = rel[:idx]
		}
		raw, mimeType, err := coremarket.ResolveSafeReadmeImage(dir, rel)
		if err != nil {
			return nil, err
		}
		if mimeType == "image/svg+xml" {
			return ui.ParseSVG(raw)
		}
		return ui.DecodeBitmap(raw)
	}
}

func buildDetailPromptsSection(c *ui.Context, p theme.Palette, entry coremarket.Entry, onTry func(string)) {
	ui.Column(c.Key("market-detail-prompts")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Text(c, "试试这样问").FontSize(marketFontDetail).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		for i, pr := range entry.Prompts {
			promptText := strings.TrimSpace(pr)
			if promptText == "" {
				continue
			}
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("market-detail-prompt-%s-%d", entry.ID, i))).
				FillWidth().Padding(theme.Space10, theme.Space12+2).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(promptText)
			bg := p.Card
			if btn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(btn.Background(bg).Border(1, p.LineSoft))
			btn.OnClick(func() { onTry(promptText) })
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, icons.Sparkles).Size(14, 14).TextColor(p.Accent).Shrink(0)
					ui.Text(c, promptText).FontSize(marketFontLabel).TextColor(p.Ink).Grow(1).MinWidth(0)
				})
			})
		}
	})
}

func buildDetailReadmeSection(
	c *ui.Context, p theme.Palette, entry coremarket.Entry, pluginDir string,
	readme string, loadingReadme bool, readmeErr string, onOpenURL func(string),
) {
	ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
	readmeCol := ui.Column(c.Key("market-detail-readme-" + entry.ID)).FillWidth().Gap(theme.Space8)
	mdHolder := ui.Local(readmeCol, "market-md-opts", func() struct {
		opts      markdown.Options
		onOpen    func(string)
		pluginDir string
	} {
		return struct {
			opts      markdown.Options
			onOpen    func(string)
			pluginDir string
		}{}
	})
	mdHolder.onOpen = onOpenURL
	mdHolder.opts.ImageScope = entry.ID + "@" + entry.Version + "@" + pluginDir
	if mdHolder.pluginDir != pluginDir || (pluginDir != "" && mdHolder.opts.LoadImage == nil) {
		mdHolder.pluginDir = pluginDir
		mdHolder.opts.LoadImage = SafeReadmeImageLoader(pluginDir)
	}
	if mdHolder.opts.OnLink == nil {
		mdHolder.opts.OnLink = func(raw string) {
			if mdHolder.onOpen != nil {
				mdHolder.onOpen(raw)
			}
		}
	}
	readmeCol.Children(func() {
		if loadingReadme && strings.TrimSpace(readme) == "" {
			ui.Text(c, "正在加载详细介绍…").FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		if strings.TrimSpace(readmeErr) != "" && strings.TrimSpace(readme) == "" {
			ui.Text(c, "读取 README 失败："+readmeErr).FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		body := strings.TrimSpace(readme)
		if body == "" {
			body = strings.TrimSpace(entry.Description)
		}
		if body == "" {
			ui.Text(c, "该条目未提供更多介绍。").FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		markdown.View(c, body, &mdHolder.opts)
	})
}
