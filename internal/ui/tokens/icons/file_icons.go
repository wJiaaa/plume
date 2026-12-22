// file_icons.go 定义高频编程语言与专业文件类型的 24×24 单色线形 SVG 图标，供 FileLookFor 与名称表复用。
package icons

// 高频编程语言、框架与专业文档文件图标（沿用 24×24 居中口径与 currentColor 着色，适配 12–16px 小尺寸清晰识别）。
var (
	// FileTypeScript 表示 TypeScript 源码与声明文件（圆角徽标内嵌 TS 线形字标）。
	FileTypeScript = svgStroke("1.75", `<rect x="3" y="3" width="18" height="18" rx="3"/><path d="M6.8 9.2h4.6M9.1 9.2v6"/><path d="M16.9 10.2a1.7 1.7 0 0 0-2.5.4c-.3.8.4 1.3 1.4 1.7 1.1.4 1.6.9 1.3 1.8a1.9 1.9 0 0 1-3 .7"/>`)

	// FileJavaScript 表示 JavaScript 源码文件（圆角徽标内嵌 JS 线形字标）。
	FileJavaScript = svgStroke("1.75", `<rect x="3" y="3" width="18" height="18" rx="3"/><path d="M10.7 9v5a1.6 1.6 0 0 1-2.9.9"/><path d="M16.9 10.2a1.7 1.7 0 0 0-2.5.4c-.3.8.4 1.3 1.4 1.7 1.1.4 1.6.9 1.3 1.8a1.9 1.9 0 0 1-3 .7"/>`)

	// FileReact 表示 React JSX/TSX 组件文件（三轨道原子结构与中心核）。
	FileReact = svgStroke("1.65", `<circle cx="12" cy="12" r="1.8" fill="currentColor" stroke="none"/><ellipse cx="12" cy="12" rx="9.4" ry="3.7"/><g transform="rotate(60 12 12)"><ellipse cx="12" cy="12" rx="9.4" ry="3.7"/></g><g transform="rotate(-60 12 12)"><ellipse cx="12" cy="12" rx="9.4" ry="3.7"/></g>`)

	// FileGo 表示 Go 源码与模块定义文件（双字母 GO 宽体线标）。
	FileGo = svgStroke("2", `<path d="M10.8 9.1a4.2 4.7 0 1 0 .2 5.6v-2.5H7.7"/><ellipse cx="17.2" cy="12" rx="3.8" ry="4.7"/>`)

	// FilePython 表示 Python 源码文件（双蛇咬合几何轮廓）。
	FilePython = svgStroke("1.65", `<path d="M12 3.5c-3.3 0-3.1 1.5-3.1 1.5v2h4.6v.9H6.9S4 7.8 4 11.7c0 3.2 2.1 3.5 2.1 3.5h1.6v-2s-.1-2.2 2.2-2.2h3.7s2.1 0 2.1-2V5.6S15.9 3.5 12 3.5Z"/><path d="M12 20.5c3.3 0 3.1-1.5 3.1-1.5v-2h-4.6v-.9h6.6s2.9.1 2.9-3.8c0-3.2-2.1-3.5-2.1-3.5h-1.6v2s.1 2.2-2.2 2.2h-3.7s-2.1 0-2.1 2v3.4S8.1 20.5 12 20.5Z"/><circle cx="10.2" cy="5.9" r="0.85" fill="currentColor" stroke="none"/><circle cx="13.8" cy="18.1" r="0.85" fill="currentColor" stroke="none"/>`)

	// FileRust 表示 Rust 源码与 Cargo 清单文件（八齿齿轮环与中心 R 字标）。
	FileRust = svgStroke("1.7", `<circle cx="12" cy="12" r="7.4"/><path d="M12 2.6v2M12 19.4v2M2.6 12h2M19.4 12h2M5.4 5.4l1.4 1.4M17.2 17.2l1.4 1.4M18.6 5.4l-1.4 1.4M6.8 17.2l-1.4 1.4"/><path d="M9.6 15.4V8.6h2.7a1.9 1.9 0 0 1 0 3.8H9.6M12.3 12.4l2.2 3"/>`)

	// FileDocker 表示 Dockerfile 与 Compose 容器配置文件（集装箱鲸鱼轮廓）。
	FileDocker = svgStroke("1.65", `<rect x="6" y="8.8" width="3.1" height="2.9" rx="0.4"/><rect x="9.6" y="8.8" width="3.1" height="2.9" rx="0.4"/><rect x="13.2" y="8.8" width="3.1" height="2.9" rx="0.4"/><rect x="9.6" y="5.4" width="3.1" height="2.9" rx="0.4"/><path d="M3.2 12.2h14.4c.7-.8 1.9-1.1 3-.6-.4 1.3-.3 2.5.4 3.2-1.2.9-2.4 1.1-3.6.7-1.1 2-3.5 3.1-6.6 3.1-4.3 0-7.6-2.4-7.6-6.4Z"/>`)

	// FileVue 表示 Vue 单文件组件（双层嵌套 V 形标识）。
	FileVue = svgStroke("1.85", `<path d="M2.8 4.5 12 19.5 21.2 4.5h-4.3L12 12.5 7.1 4.5Z"/><path d="M8.4 4.5 12 10.3 15.6 4.5"/>`)

	// FileMarkdown 表示 Markdown 文档文件（圆角外框内嵌 M 与下箭头）。
	FileMarkdown = svgStroke("1.75", `<rect x="2.5" y="4.5" width="19" height="15" rx="2.5"/><path d="M6.2 15.2V8.8l2.7 3.4 2.7-3.4v6.4"/><path d="M16.8 8.8v6.4M14.9 13.3l1.9 1.9 1.9-1.9"/>`)
)
