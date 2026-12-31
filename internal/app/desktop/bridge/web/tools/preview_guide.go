// preview_guide.go 存放写给模型的网页内容使用说明。
package tools

const previewGuideText = "Prefer a ```ui block; use the `preview` tool, when it is available, only for content that a ```ui block cannot express or when the user asks for HTML. " +
	"The page is part of the reply, not a website: no page title, no outer card or border, no body background, margin or fixed height. " +
	"Width is the text column (about 760px, sometimes narrower) and height follows the content, so do not size anything by viewport height. " +
	"Pass the source in `html`; do not write it to a file first. Readers must see the picture and its controls at the same time: keep both within about 460px of height together, with compact labels and spacing. " +
	"Colors come from CSS variables that follow the app theme: --plume-page, --plume-text, --plume-muted, --plume-line, --plume-surface, --plume-accent, --plume-on-fill, --plume-good, --plume-bad, " +
	"and --plume-a, --plume-b, --plume-c, --plume-d for the objects being compared (one object keeps one color everywhere). Hard-code colors only when the design itself is what you are showing. " +
	"Headings, buttons, inputs, tables and code already look right, so do not restyle them: mark the chosen button with aria-pressed=\"true\", the main one with class=\"primary\". " +
	"Put a control under its label with <div class=\"field\"><label>…</label>…</div>, a set of buttons in <div class=\"options\">, and side-by-side groups in <div class=\"cols\">. The side panel is about 340px wide, so everything must also fit there. " +
	"The first screen is complete and at rest; motion starts when the user clicks and stays inside the page. At most one primary button. " +
	"When the user wants a page, screen or component designed, or versions to compare, pass `designs` instead of `html`: each one is a complete standalone document with its own colors, fonts and spacing, and the app adds the switcher and the computer/phone toggle around them. " +
	"Give 2-4 clearly different directions unless the user asked for one, fill them with realistic content, make the main controls work, and make each fit both 1280px and 390px. The page rules above (theme colors, no title, no background) do not apply inside a design. " +
	"`window.plume.state` holds JSON (<=16KB, kept, and sent to you with the user's next message); `window.plume.send(text)` posts a message (<=2000 chars, only from a real click)."

// PreviewGuideText 返回告诉模型何时画网页、怎样让网页和正文融在一起的说明。
func PreviewGuideText() string { return previewGuideText }
