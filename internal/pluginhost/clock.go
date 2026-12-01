// 宿主可注入时钟与一次性定时器抽象，便于单测确定性推进心跳、空闲回收与 60Hz 合批。
package pluginhost

import "time"

// Clock 抽象时间与一次性定时器，便于在单测中注入手动帧时钟与假时钟。
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, fn func()) Stoppable
}

// Stoppable 是可停止的一次性定时器句柄。
type Stoppable interface {
	Stop() bool
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) AfterFunc(d time.Duration, fn func()) Stoppable {
	return time.AfterFunc(d, fn)
}
