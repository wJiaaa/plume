// plugin_package.go 定义插件安装包的体积上限，插件市场安装和 plume-plugin 打包共用这一处，避免打包时放行、安装时才被拒。
package platform

// 插件安装包上限。单个程序文件的协议上限（256 MiB）更大，只约束本地开发目录；要经市场分发就得满足这里的数值。
const (
	// PluginArchiveMaxBytes 是插件压缩包（下载体积）的上限。
	PluginArchiveMaxBytes int64 = 64 << 20
	// PluginUnpackedMaxBytes 是插件解包后全部文件加起来的上限。
	PluginUnpackedMaxBytes int64 = 128 << 20
	// PluginFileMaxBytes 是插件包里单个文件的上限。
	PluginFileMaxBytes int64 = 64 << 20
	// PluginMaxFiles 是插件包里条目数的上限。
	PluginMaxFiles = 2000
)
