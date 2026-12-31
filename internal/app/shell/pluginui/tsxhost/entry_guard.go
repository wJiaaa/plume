// entry_guard.go 在插件代码之前先跑一小段宿主脚本，把读写剪贴板、打开外链这类绕过宿主的能力从运行时里拿掉，核心入口为 guardEntry。
package tsxhost

import (
	"encoding/json"
	"fmt"

	pluginruntime "plume/internal/plugin/runtime"
)

// 宿主自己的两个模块名；插件带了同名文件就拒绝加载。
const (
	guardModule = "plume-guard.js"
	entryModule = "plume-entry.js"
)

// plainTagAliases 是运行时认识、但和组件名对不上的小写标签；没列进来的一律不放行，所以漏写只会少一个别名，不会多出能力。
var plainTagAliases = []string{"col", "div", "view", "scroll", "hr", "span", "p", "progress", "input"}

// 静态检查只看源码文字，拼接、转义或遍历全局对象都能绕过它，所以在运行时直接把能力拿掉：
// 组件和函数都从 __mygo_ui 上取，先删干净，之后无论怎么导入都拿不到；字符串标签是另一条路，在分发入口按名单放行。
const guardSource = `const ui = globalThis.__mygo_ui
const app = globalThis.__mygo_app
const mount = globalThis.__mount
for (const name of %s) delete ui[name]
for (const name of Object.getOwnPropertyNames(app)) delete app[name]
const tags = Object.create(null)
for (const name of Object.getOwnPropertyNames(ui)) tags[name] = tags[name.toLowerCase()] = true
for (const name of %s) tags[name] = true
globalThis.__mount = (tag, props, children) => {
  if (typeof tag === "string" && tags[tag] !== true) throw new Error("<" + tag + "> is not available to plugins")
  return mount(tag, props, children)
}
`

// entrySource 转交插件入口的全部导出；根组件的取法与运行时一致：依次找 default、App、View。
const entrySource = `import "./%[1]s"
import * as view from %[2]s
export * from %[2]s
export default view.default !== undefined ? view.default : view.App !== undefined ? view.App : view.View
`

// guardEntry 把守卫模块和包着插件入口的模块放进 files，返回新的入口名。
// 模块按导入顺序执行，守卫排在最前且不导入任何东西，所以插件代码和内置模块都在它之后才执行。
func guardEntry(files *stagedMemFS, entry string) (string, error) {
	for _, name := range []string{guardModule, entryModule} {
		if _, taken := files.files[name]; taken {
			return "", fmt.Errorf("tsx asset %q uses a name reserved for the host", name)
		}
	}
	blocked, err := json.Marshal(pluginruntime.ForbiddenTSXExports())
	if err != nil {
		return "", fmt.Errorf("encode forbidden tsx exports: %w", err)
	}
	aliases, err := json.Marshal(plainTagAliases)
	if err != nil {
		return "", fmt.Errorf("encode plain tsx tags: %w", err)
	}
	target, err := json.Marshal("./" + entry)
	if err != nil {
		return "", fmt.Errorf("encode tsx entry: %w", err)
	}
	files.files[guardModule] = fmt.Appendf(nil, guardSource, blocked, aliases)
	files.files[entryModule] = fmt.Appendf(nil, entrySource, guardModule, target)
	return entryModule, nil
}
