// compile_wait.go 判断着色器是否真的编成了显卡程序：先用 CompileLabeled 编译，再用 WaitCompiles 等它派生的协程结束。
package shaders

import (
	"bytes"
	"context"
	"runtime/pprof"
	"time"
)

const (
	compileLabelKey   = "plume-shader-compile"
	compilePollPeriod = 25 * time.Millisecond
)

// CompileLabeled 运行 compile，并给它派生的协程打上 label 标签，供 WaitCompiles 等待。label 须全局唯一。
// 因为 MyGo 把显卡程序的编译放在自己的协程里，没有公开的完成通知，画的时候没编完就在主线程上干等，
// 而协程会继承创建者的标签，所以带标签的协程都退出了，就是真的编完了。
func CompileLabeled(ctx context.Context, label string, compile func() error) error {
	var err error
	pprof.Do(ctx, pprof.Labels(compileLabelKey, label), func(context.Context) { err = compile() })
	return err
}

// WaitCompiles 等带该标签的编译协程全部结束；ctx 取消时提前返回其错误。
func WaitCompiles(ctx context.Context, label string) error {
	ticker := time.NewTicker(compilePollPeriod)
	defer ticker.Stop()
	for compilesRunning(label) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

// compilesRunning 报告是否还有带该标签的协程在跑。
func compilesRunning(label string) bool {
	var profile bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		return false
	}
	return bytes.Contains(profile.Bytes(), []byte(label))
}
