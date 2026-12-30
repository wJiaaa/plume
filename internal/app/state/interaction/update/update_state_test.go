// update_state_test.go 验证 OTA 更新有效总字节计算及字节体积、速率与节省百分比格式化语义。
package update

import (
	"math"
	"testing"
)

func TestFormatByteSize(t *testing.T) {
	cases := []struct {
		name string
		in   int64
		want string
	}{
		{name: "negative_clamped", in: -1, want: "0 B"},
		{name: "large_negative_clamped", in: -4096, want: "0 B"},
		{name: "zero", in: 0, want: "0 B"},
		{name: "sub_kb", in: 1023, want: "1023 B"},
		{name: "exact_kb", in: 1024, want: "1.0 KB"},
		{name: "fractional_kb", in: 1536, want: "1.5 KB"},
		{name: "exact_mb", in: 1 << 20, want: "1.0 MB"},
		{name: "fractional_mb", in: 4*1024*1024 + 512*1024, want: "4.5 MB"},
		{name: "two_gb", in: 2 << 30, want: "2.00 GB"},
		{name: "fractional_gb", in: (1 << 30) + (512 << 20), want: "1.50 GB"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatByteSize(tc.in); got != tc.want {
				t.Fatalf("FormatByteSize(%d) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatByteSpeed(t *testing.T) {
	cases := []struct {
		name string
		bps  float64
		want string
	}{
		{name: "zero", bps: 0, want: ""},
		{name: "negative", bps: -128, want: ""},
		{name: "nan", bps: math.NaN(), want: ""},
		{name: "pos_inf", bps: math.Inf(1), want: ""},
		{name: "neg_inf", bps: math.Inf(-1), want: ""},
		{name: "bytes_per_sec", bps: 512.4, want: "512 B/s"},
		{name: "kb_per_sec", bps: 1536, want: "1.5 KB/s"},
		{name: "mb_per_sec", bps: 3 * 1024 * 1024, want: "3.0 MB/s"},
		{name: "gb_per_sec", bps: float64(2 << 30), want: "2.00 GB/s"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatByteSpeed(tc.bps); got != tc.want {
				t.Fatalf("FormatByteSpeed(%v) = %q, want %q", tc.bps, got, tc.want)
			}
		})
	}
}

func TestFormatSavedPercent(t *testing.T) {
	cases := []struct {
		name string
		pct  float64
		want int
	}{
		{name: "zero", pct: 0, want: 0},
		{name: "negative", pct: -12.5, want: 0},
		{name: "nan", pct: math.NaN(), want: 0},
		{name: "pos_inf", pct: math.Inf(1), want: 0},
		{name: "neg_inf", pct: math.Inf(-1), want: 0},
		{name: "round_down", pct: 42.4, want: 42},
		{name: "round_up", pct: 42.5, want: 43},
		{name: "clamp_near_100", pct: 99.99, want: 99},
		{name: "clamp_over_100", pct: 120.0, want: 99},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatSavedPercent(tc.pct); got != tc.want {
				t.Fatalf("FormatSavedPercent(%v) = %d, want %d", tc.pct, got, tc.want)
			}
		})
	}
}

func TestUpdateStateEffectiveTotalBytes(t *testing.T) {
	cases := []struct {
		name string
		st   UpdateState
		want int64
	}{
		{
			name: "prefer_live_total",
			st:   UpdateState{Total: 500, IsDelta: true, DeltaSize: 200, FullSize: 1000},
			want: 500,
		},
		{
			name: "delta_expected_size",
			st:   UpdateState{IsDelta: true, DeltaSize: 200, FullSize: 1000},
			want: 200,
		},
		{
			name: "delta_fallback_uses_full_size",
			st:   UpdateState{IsDelta: true, FallbackUsed: true, DeltaSize: 200, FullSize: 1000},
			want: 1000,
		},
		{
			name: "delta_missing_size_uses_full_size",
			st:   UpdateState{IsDelta: true, FullSize: 1000},
			want: 1000,
		},
		{
			name: "full_update_uses_full_size",
			st:   UpdateState{IsDelta: false, DeltaSize: 200, FullSize: 1000},
			want: 1000,
		},
		{
			name: "zero_when_unknown",
			st:   UpdateState{},
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.st.EffectiveTotalBytes(); got != tc.want {
				t.Fatalf("EffectiveTotalBytes() = %d, want %d", got, tc.want)
			}
		})
	}
}
