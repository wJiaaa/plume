// offer_expiry.go 封装 Offer 审批询问卡的截止时间解析、超时判定与低频秒级倒计时 Memo 挂载。
package spawnsession

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func resolveOfferExpiry(viewExpiry time.Time, payloadMs int64) time.Time {
	if !viewExpiry.IsZero() {
		return viewExpiry
	}
	if payloadMs > 0 {
		return time.UnixMilli(payloadMs)
	}
	return time.Time{}
}

func isTimestampExpiredFor(c *ui.Context, ts time.Time) bool {
	if ts.IsZero() {
		return false
	}
	if c == nil {
		c = currentUIContext()
	}
	if c != nil {
		now := c.Now()
		if (now.Year() < 2020) == (ts.Year() < 2020) {
			return !now.Before(ts)
		}
	}
	return !time.Now().Before(ts)
}

func formatOfferExpiry(now, expiresAt time.Time) (string, time.Duration) {
	if expiresAt.IsZero() {
		return "", 0
	}
	rem := expiresAt.Sub(now)
	if rem <= 0 {
		return "", 0
	}
	secs := int(rem.Seconds())
	wait := rem % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	return locales.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60)), wait
}

func mountOfferExpiryMemo(
	expiresAtSig *ui.Signal[time.Time],
	expiredSig *ui.Signal[bool],
	disposed *bool,
	onExpired func(),
) *ui.Memo[string] {
	c := currentUIContext()
	if c == nil {
		return nil
	}
	tickSig := ui.NewSignal[uint64](0)
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var arm func(time.Time)
	arm = func(target time.Time) {
		stopTimer()
		if target.IsZero() || (disposed != nil && *disposed) {
			return
		}
		rem := target.Sub(c.Now())
		if rem <= 0 {
			return
		}
		wait := rem % time.Second
		if wait <= 0 {
			wait = time.Second
		}
		cancel = c.After(wait, func() {
			if disposed != nil && *disposed {
				return
			}
			tickSig.Update(func(v uint64) uint64 { return v + 1 })
			if !c.Now().Before(target) {
				expiredSig.Set(true)
				stopTimer()
				if onExpired != nil {
					onExpired()
				}
				return
			}
			arm(target)
		})
	}

	arm(ui.Untrack(expiresAtSig.Get))
	first := true
	ui.Watch(expiresAtSig.Get, func(next, _ time.Time) {
		// 跳过 ui.Watch 挂载期首帧同步触发，仅响应后续到期时间变更。
		if first {
			first = false
			return
		}
		if next.IsZero() {
			stopTimer()
			return
		}
		if !c.Now().Before(next) {
			stopTimer()
			expiredSig.Set(true)
			if onExpired != nil {
				onExpired()
			}
			return
		}
		expiredSig.Set(false)
		arm(next)
	})
	ui.OnCleanup(stopTimer)

	return ui.NewMemo(func() string {
		_ = tickSig.Get()
		exp := expiresAtSig.Get()
		text, _ := formatOfferExpiry(c.Now(), exp)
		return text
	})
}
