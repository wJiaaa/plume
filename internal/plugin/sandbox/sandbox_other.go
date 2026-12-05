//go:build !darwin && !linux && !windows

// sandbox_other.go 在未实现原生隔离后端的平台上严格回退为 DenySandboxLauncher（零 PID）。
package sandbox

import pluginhost "plume/internal/plugin/host"

func newPlatformLauncher(_ Options) pluginhost.SandboxLauncher {
	return pluginhost.DenySandboxLauncher{}
}
