// Package locales 承载 Plume 全站国际化文案目录（由 mygo i18n 自动生成的响应式词条）、
// 当前界面语言查询与保留 errors.Is / errors.As 链路的本地化错误包装原语。
//
// 职责边界与不变量：
//   - catalog_gen.go 由 zh-Hans.json 与 en.json 经 go tool mygo i18n 生成，禁止手工编辑；
//   - 所有上层 UI 视图须通过函数闭包/Memo 惰性读取词条，避免挂载态体直调触发整树重建。
package locales
