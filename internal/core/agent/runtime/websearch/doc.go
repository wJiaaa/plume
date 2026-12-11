// Package websearch 提供 Plume L1 网页搜索与网页抓取核心引擎（零 GUI 依赖、纯 Go 无 cgo）。
// 支持 6 大搜索源（Tavily / DeepSeek / Brave Search / Exa / DuckDuckGo 速答 / DuckDuckGo 网页）+ 自动选源、
// vault 加密凭据持久化、30s 搜索超时与 8 条结果上限，以及安全受控的 web_fetch（同站 3 跳、2MB 流式上限、HTML→Markdown 与 scratch 溢出落盘）。
package websearch
