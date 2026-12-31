// stdio_pipes.go 提供跨平台子进程三路 stdio 管道创建（CreateStdioPipes）与安全批量关句柄（CloseOSFiles）原语，
// 供插件启动器 Unix/Windows 双端实现与受控 procstdio 子进程管理共用。
package launcher

import "os"

// CloseOSFiles 安全关闭一组非空 OS 文件句柄，用于管道回滚或父子端交接清理。
func CloseOSFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			// 管道回滚或父子端交接清理阶段忽略重复关闭错误。
			_ = f.Close()
		}
	}
}

// CreateStdioPipes 原子创建 stdin/stdout/stderr 三对 OS 管道（依次返回 [inR, inW, outR, outW, errR, errW]）；
// 任一对创建失败时自动关闭已创建句柄，防止文件描述符泄漏。
func CreateStdioPipes() (pipes [6]*os.File, err error) {
	for i := 0; i < 6; i += 2 {
		r, w, perr := os.Pipe()
		if perr != nil {
			CloseOSFiles(pipes[:i]...)
			return pipes, perr
		}
		pipes[i], pipes[i+1] = r, w
	}
	return pipes, nil
}
