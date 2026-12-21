//go:build !darwin || ios

// swipe_nav_other.go 为非 macOS 桌面平台提供触控板双指历史导航偏好默认值。
package platform

// TrackpadSwipeNavigationEnabled 报告系统触控板是否允许双指水平轻扫历史导航。
func TrackpadSwipeNavigationEnabled() bool {
	return true
}
