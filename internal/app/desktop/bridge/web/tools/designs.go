// designs.go 把几个前端设计方案合成一个可以切换着看的页面：每个方案在自己的框里运行，
// 互不影响样式，并能在电脑和手机宽度之间切换。
package tools

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
)

const (
	maxDesigns         = 6
	maxDesignNameRunes = 24
	deviceComputer     = "computer"
	devicePhone        = "phone"
)

//go:embed designs.css
var designsCSS string

//go:embed designs.js
var designsJS string

const (
	computerIconSVG = `<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="1.8" y="2.6" width="12.4" height="8.4" rx="1.4"/><path d="M5.6 13.6h4.8M8 11v2.6"/></svg>`
	phoneIconSVG    = `<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="4.2" y="1.6" width="7.6" height="12.8" rx="1.8"/><path d="M7.2 12.2h1.6"/></svg>`
)

// designInput 是一个设计方案；HTML 为可以独立打开的完整页面。
type designInput struct {
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
	HTML string `json:"html"`
}

// composeDesigns 生成包含全部方案的页面；device 为空时可以切换电脑与手机宽度。
func composeDesigns(designs []designInput, device string) (string, error) {
	if len(designs) > maxDesigns {
		return "", fmt.Errorf("preview: at most %d designs", maxDesigns)
	}
	device = strings.ToLower(strings.TrimSpace(device))
	if device != "" && device != deviceComputer && device != devicePhone {
		return "", fmt.Errorf("preview: device must be %q or %q; omit it to offer both widths", deviceComputer, devicePhone)
	}
	seen := make(map[string]bool, len(designs))
	clean := make([]designInput, 0, len(designs))
	noted := false
	for i, d := range designs {
		d.Name, d.Note = browserdata.SanitizeSingleLine(d.Name, maxDesignNameRunes), strings.TrimSpace(d.Note)
		if d.Name == "" || seen[d.Name] {
			return "", fmt.Errorf("preview: design %d needs its own short name", i+1)
		}
		if strings.TrimSpace(d.HTML) == "" {
			return "", fmt.Errorf("preview: design %q has no html", d.Name)
		}
		seen[d.Name], noted = true, noted || d.Note != ""
		clean = append(clean, d)
	}

	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"designs": clean, "only": device}); err != nil {
		return "", fmt.Errorf("preview: encode designs: %w", err)
	}
	// 只处理会提前结束脚本节点的写法，其余原样保留，避免体积成倍变大。
	payload := strings.NewReplacer("</", `<\/`, "<!--", `\u003c!--`, "<script", `\u003cscript`).Replace(strings.TrimSpace(data.String()))

	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><style>" + designsCSS + "</style></head><body>")
	if len(clean) > 1 || device == "" {
		b.WriteString(`<div class="bar">`)
		if len(clean) > 1 {
			b.WriteString(`<div class="picks">`)
			for _, d := range clean {
				b.WriteString(`<button type="button">` + html.EscapeString(d.Name) + `</button>`)
			}
			b.WriteString(`</div>`)
		}
		if device == "" {
			computer, phone := html.EscapeString(locales.PreviewWebWidthComputer()), html.EscapeString(locales.PreviewWebWidthPhone())
			b.WriteString(`<div class="widths"><button type="button" data-width="` + deviceComputer + `" aria-label="` + computer + `">` + computerIconSVG + `<span>` + computer +
				`</span></button><button type="button" data-width="` + devicePhone + `" aria-label="` + phone + `">` + phoneIconSVG + `<span>` + phone + `</span></button></div>`)
		}
		b.WriteString(`</div>`)
	}
	if noted {
		b.WriteString(`<p class="note">`)
		for _, d := range clean {
			b.WriteString(`<span>` + html.EscapeString(d.Note) + `</span>`)
		}
		b.WriteString(`</p>`)
	}
	b.WriteString(`<div class="stage"></div><script type="application/json" id="designs">` + payload + `</script><script>` + designsJS + `</script></body></html>`)
	return b.String(), nil
}
