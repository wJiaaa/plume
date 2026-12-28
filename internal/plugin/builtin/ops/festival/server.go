// server.go 实现 plume.festival 的服务端：启动和挂载时按当天日期发布首页背景，之后只在换了节日时更新。
package festival

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// 电脑睡眠时计时器会停走，所以按小时复查日期，而不是一次睡到零点。
const recheckEvery = time.Hour

type service struct {
	now   func() time.Time
	every time.Duration

	mu        sync.Mutex
	published bool
	shown     season
	revision  uint64
}

// ContractSpec 返回便于应用壳层零 pluginsdk 导入装配的内置契约插件清单与双向流运行器。
func ContractSpec(id pluginapi.Identity) (pluginapi.Manifest, func(context.Context, io.Reader, io.Writer) error) {
	id = normalizeIdentity(id)
	return buildManifest(id), func(ctx context.Context, in io.Reader, out io.Writer) error {
		return newServer(id, time.Now, recheckEvery).RunStream(ctx, in, out)
	}
}

func newServer(id pluginapi.Identity, now func() time.Time, every time.Duration) *pluginsdk.Server {
	srv := pluginsdk.New(id)
	svc := &service{now: now, every: every}
	// 以下注册在未启动的新 Server 上只做一次，恒定成功。
	_ = srv.OnStarted(svc.run)
	_ = srv.OnUIMount(func(ctx context.Context, _ pluginapi.UIMountRequest, host *pluginsdk.Host) error {
		return svc.publish(ctx, host)
	})
	return srv
}

// run 发布当天的背景并按小时复查。发布失败多半是宿主正在关闭；没关的话下次复查会再试。
func (s *service) run(ctx context.Context, host *pluginsdk.Host) {
	tick := time.NewTicker(s.every)
	defer tick.Stop()
	for {
		_ = s.publish(ctx, host)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// publish 发布当天的背景；和已经发布的是同一个节日时什么都不做。
func (s *service) publish(ctx context.Context, host *pluginsdk.Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	today := seasonOn(now)
	if s.published && today == s.shown {
		return nil
	}
	s.revision++
	if err := host.PublishDocument(ctx, s.revision, documentFor(today, now)); err != nil {
		return err
	}
	s.published, s.shown = true, today
	return nil
}

func documentFor(s season, now time.Time) uischema.Document {
	spec := backdropFor(s, now)
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotHomeBackdrop,
		ID:            backdropSlotID,
		Title:         "节日氛围",
		Disabled:      spec == nil,
		HomeBackdrop:  spec,
	}
}
