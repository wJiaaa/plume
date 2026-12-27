//go:build !race

// race_disabled_test.go 在常规无 -race 构建下标记竞态检测器未启用，逐帧像素比对全量执行。
package composer

const raceDetectorEnabled = false
