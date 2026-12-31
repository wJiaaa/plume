// seed.go 把随包携带的着色器字节码放进缓存目录：已有的不动，写入先落临时文件再改名。
package shadercache

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"plume/internal/infra/storage/atomicfile"
)

// seed 把 files 里的 *.dxbc 补进 dir，返回新放入的个数。多个进程同时启动时互不影响，内容按指纹命名，不会串。
func seed(files fs.FS, dir string) (added int, err error) {
	names, err := fs.Glob(files, "*.dxbc")
	if err != nil || len(names) == 0 {
		return 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	var failed []error
	for _, name := range names {
		target := filepath.Join(dir, name)
		if info, statErr := os.Stat(target); statErr == nil && info.Size() > 0 {
			continue
		}
		if err := place(files, name, target); err != nil {
			failed = append(failed, err)
			continue
		}
		added++
	}
	return added, errors.Join(failed...)
}

// place 先写临时文件再改名。不强制刷盘：启动时一口气写几十份会拖慢首次打开，断电写坏了 MyGo 也认得出来并重新编译。
func place(files fs.FS, name, target string) error {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = atomicfile.RenameWithRetry(tmp.Name(), target)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}
