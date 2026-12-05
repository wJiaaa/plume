// preload.go 嵌入内置浏览器的全帧 Preload JS 垫片（Agent/人工弹窗模式切换、DOM 快照、遮挡点击与元素检查）。
package browser

import _ "embed"

//go:embed preload.js
var browserPreloadJS string

// PreloadScript 返回注入 PageOptions.PreloadScript（配合 PreloadAllFrames: true）的脚本文本。
func PreloadScript() string {
	return browserPreloadJS
}
