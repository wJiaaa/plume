// sync_retry.go 决定 Chrome 登录同步失败后是暂停等用户处理，还是自己退避重试，核心入口为 poll。
package chromesync

import (
	"context"
	"errors"
	"time"
)

// maxSyncRetryDelay 是连续失败时两次重试之间的最长间隔。
const maxSyncRetryDelay = 5 * time.Minute

// needsUserAction 报告这次失败是不是只有用户能解决：没给完全磁盘访问、没答应钥匙串弹框，或系统不支持。
// 只有这几种才暂停；重试钥匙串会反复弹框，所以用户拒绝过或没理会，都不再自己试。
func needsUserAction(err error) bool {
	return errors.Is(err, ErrFDARequired) || errors.Is(err, ErrChromeSyncUnsupported) || keychainNotGranted(err)
}

// keychainNotGranted 报告钥匙串弹框是不是没得到用户同意：点了拒绝，或到点没人理。
func keychainNotGranted(err error) bool {
	return errors.Is(err, ErrKeychainDenied) || errors.Is(err, ErrKeychainUnanswered)
}

// pausesOn 报告这次失败后要不要显示为已暂停：需要用户处理，或者后台没有轮询会替用户重试。
func (s *ChromeSyncer) pausesOn(err error) bool {
	return err != nil && (needsUserAction(err) || !s.IsPolling())
}

// syncRetryDelay 返回连续失败 failures 次后的等待时间：从正常周期起每次翻倍，到 5 分钟封顶。
func syncRetryDelay(interval time.Duration, failures int) time.Duration {
	delay := interval
	for range failures - 1 {
		if delay *= 2; delay >= maxSyncRetryDelay {
			return max(interval, maxSyncRetryDelay)
		}
	}
	return delay
}

// poll 是后台轮询协程体：先同步一次并把结果交给 first，之后按周期继续，直到取消或需要用户处理。
func (s *ChromeSyncer) poll(ctx context.Context, interval time.Duration, first chan<- error) {
	err := s.syncOnce(ctx, true)
	first <- err
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failures := 0
	for {
		if ctx.Err() != nil || needsUserAction(err) {
			return
		}
		if err != nil {
			failures++
		} else {
			failures = 0
		}
		ticker.Reset(syncRetryDelay(interval, failures))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err = s.syncOnce(ctx, false)
		}
	}
}
