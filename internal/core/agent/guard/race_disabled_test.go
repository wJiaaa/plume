//go:build !race

// race_disabled_test.go 在非 -race 编译下标记竞态检测器未启用，保持严格吞吐耗时上限校验。
package guard

const raceDetectorEnabled = false
