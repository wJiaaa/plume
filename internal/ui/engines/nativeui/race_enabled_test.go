//go:build race

// race_enabled_test.go 在 -race 编译下标记竞态检测器已启用，供纯解析/求值墙钟预算测试跳过 5–10 倍插桩放大。
package nativeui

const raceDetectorEnabled = true
