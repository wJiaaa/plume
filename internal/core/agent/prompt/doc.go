// Package prompt 承载 Plume 系统提示词 8 段拼装、项目指令发现、身份预设存储、首轮冻结增量、工具确定性排序与日期外置。
//
// 内嵌于 templates/*.md 的英文提示词模板标为 i18n-exempt，不随界面语言变动，以最大化上游模型前缀缓存命中率。
package prompt
