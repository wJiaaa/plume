//go:build !darwin || ios

// font_smoothing_other.go 在非 macOS 平台上提供字体平滑同步的空实现。
package main

func applyMacFontSmoothing(bool) {}
