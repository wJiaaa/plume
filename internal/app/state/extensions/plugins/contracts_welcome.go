// contracts_welcome.go 定义第 15 类内置插件扩展槽 WelcomeLineContributor（欢迎页每日一句）及其注册表派发方法。
package plugins

import "context"

// WelcomeLineContributor 向新对话欢迎页问候下方贡献异步替换的副标题文案（如「每日一句」）。
// 只要有已启用插件实现本接口且 HasWelcomeLine 返回 true，欢迎页先留 1 行空占位防输入框跳动，加载完成后原地淡入。
type WelcomeLineContributor interface {
	HasWelcomeLine() bool
	CurrentWelcomeLine(locale string) (text string, ready bool)
	RefreshWelcomeLine(ctx context.Context, locale string)
}

// WelcomeLineContributors 返回所有已启用的欢迎页副标题贡献者。
func (r *Registry) WelcomeLineContributors() []WelcomeLineContributor {
	return collectContributors[WelcomeLineContributor](r)
}

// ActiveWelcomeLineContributor 返回首个声明接管欢迎页副标题的已启用插件。
func (r *Registry) ActiveWelcomeLineContributor() WelcomeLineContributor {
	for _, wc := range r.WelcomeLineContributors() {
		if wc.HasWelcomeLine() {
			return wc
		}
	}
	return nil
}
