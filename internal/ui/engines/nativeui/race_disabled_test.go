//go:build !race

// race_disabled_test.go 在常规无 -race 构建下标记竞态检测器未启用，确保所有解析/求值墙钟预算门槛全量执行。
package nativeui

const raceDetectorEnabled = false
