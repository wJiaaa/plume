//go:build race

// race_enabled_test.go 在 -race 编译下标记竞态检测器已启用，供逐帧整窗拍图的测试跳过插桩后数十倍的耗时。
package composer

const raceDetectorEnabled = true
