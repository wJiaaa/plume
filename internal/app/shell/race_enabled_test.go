//go:build race

// race_enabled_test.go 在 -race 编译下标记竞态检测器已启用，供纯帧预算/压测类测试跳过 5–10 倍插桩耗时。
package shell

const raceDetectorEnabled = true
