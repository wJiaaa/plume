//go:build e2e

// welcome_fox_e2e.go 仅在 -tags=e2e 构建下将首页像素狐狸的逐帧姿态与坐标轨迹写入可选探针文件，供真机验收精准对帧。
package composer

import (
	"fmt"
	"os"
	"time"

	"plume/internal/ui/atoms/mascot/pixelfox"
)

var (
	welcomeFoxTracePath = os.Getenv("PLUME_FOX_E2E_TRACE")
	welcomeFoxTraceFile *os.File
)

// recordWelcomeFoxTrace 仅在 UI 主线程回调中顺序调用，无需互斥锁。
func recordWelcomeFoxTrace(ctrl *pixelfox.Controller, alpha float64) {
	if ctrl == nil || welcomeFoxTracePath == "" {
		return
	}
	gx, gy := ctrl.Gaze()
	hx, hy := ctrl.HeadGaze()
	act, actT := ctrl.Action()
	pose := ctrl.Pose()
	fx, fy, fh := ctrl.Pos()
	line := fmt.Sprintf(
		"{\"ts_ms\":%d,\"clock\":%.4f,\"gazeX\":%d,\"gazeY\":%d,\"headX\":%d,\"headY\":%d,\"fy\":%d,\"earL\":%q,\"eyes\":%q,\"mouth\":%d,\"prop\":%q,\"body\":%q,\"reduced\":%t,\"act\":%q,\"actT\":%.4f,\"foxX\":%.2f,\"foxY\":%.2f,\"foxH\":%.2f,\"alpha\":%.4f}\n",
		time.Now().UnixMilli(), ctrl.Clock(), gx, gy, hx, hy, pose.FY, pose.EarL, pose.Eyes, pose.Mouth, pose.Prop, pose.Body, ctrl.ReducedMotion(), act, actT, fx, fy, fh, alpha,
	)

	if welcomeFoxTraceFile == nil {
		f, err := os.OpenFile(welcomeFoxTracePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return
		}
		welcomeFoxTraceFile = f
	}
	// 探针写入失败不影响界面交互与渲染，刻意忽略写入错误。
	_, _ = welcomeFoxTraceFile.WriteString(line)
}
