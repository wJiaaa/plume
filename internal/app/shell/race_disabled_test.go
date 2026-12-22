//go:build !race

// race_disabled_test.go 在常规无 -race 构建下标记竞态检测器未启用，确保所有性能与帧预算测试全量执行。
package shell

const raceDetectorEnabled = false
