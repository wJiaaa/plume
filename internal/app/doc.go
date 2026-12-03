// Package app 承载 Plume 桌面端应用主壳、窗口生命周期、多视图编排与交互控制器。
//
// 本包作为展示编排层位于依赖图顶端（仅被根包 main 入口调用），
// 内部按领域前缀文件簇组织（app_* / chat_* / composer_* / sidebar_* / panel_* /
// settings_* / overlays_* / desktop_* / preferences_* 等），严格遵循 ADR-0004：
// 领域逻辑下沉至 internal/<domain>，通用控件沉淀至 internal/ui/<category>，
// 后续新增独立业务域不得继续向本包堆叠文件，生产文件数受 CI 棘轮基线约束只减不增。
package app
