//go:build e2e

// e2e_attach_e2e.go 仅在 -tags=e2e 构建下返回测试预设附件路径，避免真机验收弹系统文件对话框抢占焦点。
package platform

import (
	"os"
	"strings"
)

// E2EAttachFilePath 返回端到端验收通过环境变量注入的临时附件路径（未设置时返回空串）。
func E2EAttachFilePath() string {
	return strings.TrimSpace(os.Getenv("PLUME_E2E_ATTACH_FILE"))
}
