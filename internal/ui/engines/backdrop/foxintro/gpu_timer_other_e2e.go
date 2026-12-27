//go:build e2e && !darwin

package foxintro

import "image"

type nativeWindowInfo struct {
	Valid        bool    `json:"valid"`
	Opaque       bool    `json:"opaque"`
	IgnoreMouse  bool    `json:"ignore_mouse"`
	KeyWindow    bool    `json:"key_window"`
	Visible      bool    `json:"visible"`
	Level        int     `json:"level"`
	WindowNumber uint32  `json:"window_number"`
	Alpha        float64 `json:"alpha"`
	OriginX      int     `json:"origin_x"`
	OriginY      int     `json:"origin_y"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
}

func initGPUHardwareTimer() bool { return false }

func setGPUHardwareTimerEnabled(_ bool) {}

func drainFrameGPUHardwareMs() (float64, int) { return 0, 0 }

func sampleGPUUtilization() string { return "unavailable" }

func sampleGPUUtilizationPct() (int, string) { return -1, "unavailable" }

func inspectNativeWindow(_ uintptr) nativeWindowInfo { return nativeWindowInfo{} }

func captureOwnWindowByNumber(_ uint32) (*image.RGBA, bool) { return nil, false }
