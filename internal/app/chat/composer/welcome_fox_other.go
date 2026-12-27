//go:build !e2e

// welcome_fox_other.go 在非 e2e 生产构建下提供零开销的像素狐狸轨迹空桩。
package composer

import "plume/internal/ui/atoms/mascot/pixelfox"

func recordWelcomeFoxTrace(_ *pixelfox.Controller, _ float64) {}
