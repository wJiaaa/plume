// checker.go 定义交互网页离屏预检接口 OffscreenChecker 与检查结果模型。
package preview

import "context"

// CheckResult 描述离屏预检（check: true）采集到的运行期诊断与渲染快照。
type CheckResult struct {
	ScreenshotPNG []byte   `json:"-"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	Height        int      `json:"height"`
	Width         int      `json:"width,omitempty"`
}

// AllErrors 合并未捕获异常与控制台错误，用于判断是否允许无异常发布。
func (r CheckResult) AllErrors() []string {
	total := len(r.Exceptions) + len(r.ConsoleErrors)
	if total == 0 {
		return nil
	}
	out := make([]string, 0, total)
	out = append(out, r.Exceptions...)
	out = append(out, r.ConsoleErrors...)
	return out
}

// OK 返回离屏预检是否零异常且零控制台错误。
func (r CheckResult) OK() bool {
	return len(r.Exceptions) == 0 && len(r.ConsoleErrors) == 0
}

// OffscreenChecker 由 L3 MyGo 临时沙箱 WebView 或无头测试 Fake 实现。
type OffscreenChecker interface {
	Check(ctx context.Context, snap Snapshot) (CheckResult, error)
}
