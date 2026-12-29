// attachments.go 实现基于宿主 pickPaths/fileDrop 路径白名单的本机附件缩略图条 <PlumeAttachmentStrip>
// 与已发送附件展示组件 <PlumeAttachments>，严格拦截白名单外的任意本机路径与符号链接。
package media

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeAttachmentStripProps struct {
	Key      string       `json:"key,omitempty"`
	Paths    string       `json:"paths"`
	OnRemove func(string) `json:"onRemove,omitempty"`
}

type plumeAttachmentsProps struct {
	Key       string `json:"key,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Paths     string `json:"paths"`
}

func parseAttachmentPathList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if json.Unmarshal([]byte(trimmed), &list) == nil {
			return list
		}
	}
	parts := strings.Split(trimmed, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if clean := strings.TrimSpace(p); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func filterWhitelistedAttachmentPaths(h Hooks, raw []string) []string {
	// Fail-closed：未注入路径白名单过滤器时严禁放行任何本机路径，杜绝越界读取。
	if h.FilterAuthorizedPaths == nil || len(raw) == 0 {
		return nil
	}
	return h.FilterAuthorizedPaths(raw)
}

func mountPlumeAttachmentStrip(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-att-strip")
	}
	pathsFn := p.StringFunc("paths")
	onRemove := p.Callback("onRemove")

	filtered := ui.NewMemoFunc(func() []string {
		return filterWhitelistedAttachmentPaths(h, parseAttachmentPathList(pathsFn()))
	}, slices.Equal)

	handleRemove := func(path string) {
		h.markTrustedInput()
		if onRemove != nil {
			onRemove(path)
		}
	}

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.NoShrink(true))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.Show(func() bool { return len(filtered.Get()) > 0 }, func() {
			if h.BuildAttachmentStrip != nil && h.BuildAttachmentStrip(h.PluginID, h.SurfaceID, baseKey+"-host", filtered.Get, handleRemove) {
				return
			}
			renderFallbackAttachmentStrip(baseKey, filtered.Get, handleRemove)
		})
	})
}

func mountPlumeAttachments(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-atts")
	}
	pathsFn := p.StringFunc("paths")
	sessionIDFn := p.StringFunc("sessionId")

	filtered := ui.NewMemoFunc(func() []string {
		return filterWhitelistedAttachmentPaths(h, parseAttachmentPathList(pathsFn()))
	}, slices.Equal)

	box := ui.Column().Key(baseKey).Style(s.MaxWidth(s.Percent(100)))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.Show(func() bool { return len(filtered.Get()) > 0 }, func() {
			ui.DynamicOn(func() string {
				return strings.TrimSpace(sessionIDFn()) + "\x00" + strings.Join(filtered.Get(), "\x00")
			}, func(_ string) {
				paths := ui.Untrack(filtered.Get)
				if len(paths) == 0 {
					return
				}
				if h.BuildSentAttachments != nil && h.BuildSentAttachments(h.PluginID, h.SurfaceID, baseKey+"-host", strings.TrimSpace(ui.Untrack(sessionIDFn)), paths) {
					return
				}
				renderFallbackAttachmentStrip(baseKey, func() []string { return paths }, nil)
			})
		})
	})
}

func renderFallbackAttachmentStrip(baseKey string, paths func() []string, onRemove func(string)) {
	pal := theme.Reader()
	ui.Row().Key(baseKey+"-fallback").Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Wrap(true), s.Align(s.Center)).Children(func() {
		ui.For(paths, func(path string) string { return path }, func(path string) {
			name := filepath.Base(path)
			look := icons.FileLookFor(name, false, false)
			ui.Row().Key(fmt.Sprintf("%s-item-%s", baseKey, name)).Style(
				s.Align(s.Center), s.Gap(theme.Space4), s.Padding(theme.Space4, theme.Space8),
				s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ui.Icon(look.Icon).Style(
					s.Width(14), s.Height(14), s.NoShrink(true),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return look.Color(cur.DarkMix) })),
				)
				ui.Text(name).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Text))
				if onRemove != nil {
					target := path
					action.IconButton(action.IconSpec{
						Key:      fmt.Sprintf("%s-rm-%s", baseKey, name),
						Icon:     icons.Close,
						Label:    func() string { return name },
						Size:     18,
						IconSize: 11,
						OnClick:  func() { onRemove(target) },
					})
				}
			})
		})
	})
}
