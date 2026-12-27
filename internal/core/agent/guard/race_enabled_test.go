//go:build race

// race_enabled_test.go 在 -race 编译下标记竞态检测器已启用，供吞吐墙钟门槛跳过竞态插桩放大。
package guard

const raceDetectorEnabled = true
