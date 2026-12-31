// seed_windows.go 在进程初始化时放入字节码。Go 按导入路径顺序初始化互不依赖的包，本包不依赖任何界面包，路径又排在它们前面，会先于它们执行。
package shadercache

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed compiled
var compiled embed.FS

func init() {
	root, err := os.UserCacheDir()
	if err != nil {
		return
	}
	files, err := fs.Sub(compiled, "compiled")
	if err != nil {
		return
	}
	// 目录与 MyGo 的磁盘缓存一致；放不进去只是回到现场编译，不影响启动，因此不上报。
	_, _ = seed(files, filepath.Join(root, "MyGo", "ShaderCache"))
}
