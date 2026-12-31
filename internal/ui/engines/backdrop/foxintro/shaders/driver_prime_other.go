//go:build !windows

// driver_prime_other.go 说明这些平台无须预先使用显卡驱动：编译着色器时已经做成了能直接画的显卡程序。
package shaders

import (
	"context"

	"github.com/egoist/mygo/ui"
)

// PrimesDriver 表示显卡驱动第一次用到每个着色器时还要自己再编译一遍；这些平台没有这一步。
const PrimesDriver = false

// PrimeDriver 在这些平台上无事可做。
func PrimeDriver(context.Context, []func(*ui.Painter)) error { return nil }
