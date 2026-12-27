// ui_lifecycle.go 实现 plume.sessions 插件的设置页 UI 表面挂载与卸载生命周期管理（OnUIMount/OnUIUnmount）：
// 校验本插件槽位与单调 MountSeq，卸载时注销设置表面并立即取消该表面绑定的在途统计查询。
package sessions

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type mountedSettingsSurface struct {
	SurfaceID string
	SlotID    string
	SessionID string
	MountSeq  uint64
	mountCtx  context.Context
	cancel    context.CancelFunc
}

func isValidSessionsSettingsSlot(kind pluginapi.UISlotKind, slotID string) bool {
	sid := strings.TrimSpace(slotID)
	if kind == pluginapi.UISlotNativeSettings || (kind == "" && sid == SettingsSlotID) {
		return sid == "" || sid == SettingsSlotID
	}
	return false
}

func (s *sessionsService) handleUIMount(ctx context.Context, req pluginapi.UIMountRequest, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	targetHost := s.currentHost(host)
	if !isValidSessionsSettingsSlot(req.Kind, req.SlotID) {
		return pluginapi.NewError(pluginapi.CodeNotFound, "unknown sessions ui slot")
	}

	surfaceID := strings.TrimSpace(req.SurfaceID)
	surfCtx, accepted := s.trackSettingsMount(surfaceID, req)
	if !accepted {
		return nil
	}
	workCtx, stop := mergeCancelContext(ctx, surfCtx)
	defer stop()
	if err := s.refreshAndPublishSettings(workCtx, targetHost); err != nil {
		s.rollbackSettingsMount(surfaceID, req.MountSeq)
		return err
	}
	return nil
}

func (s *sessionsService) trackSettingsMount(surfaceID string, req pluginapi.UIMountRequest) (context.Context, bool) {
	if surfaceID == "" {
		s.mu.Lock()
		s.settingsActive = true
		s.mu.Unlock()
		return nil, true
	}

	var prevCancel context.CancelFunc
	surfCtx, cancel := context.WithCancel(context.Background())

	s.mu.Lock()
	s.settingsActive = true
	if prev, exists := s.mountedSettings[surfaceID]; exists {
		if req.MountSeq > 0 && prev.MountSeq > 0 && req.MountSeq < prev.MountSeq {
			s.mu.Unlock()
			cancel()
			return nil, false
		}
		prevCancel = prev.cancel
	}
	s.mountedSettings[surfaceID] = mountedSettingsSurface{
		SurfaceID: surfaceID,
		SlotID:    firstNonEmpty(req.SlotID, SettingsSlotID),
		SessionID: strings.TrimSpace(req.SessionID),
		MountSeq:  req.MountSeq,
		mountCtx:  surfCtx,
		cancel:    cancel,
	}
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	return surfCtx, true
}

func (s *sessionsService) rollbackSettingsMount(surfaceID string, mountSeq uint64) {
	if surfaceID == "" {
		return
	}
	var cancel context.CancelFunc
	s.mu.Lock()
	if cur, exists := s.mountedSettings[surfaceID]; exists && cur.MountSeq == mountSeq {
		cancel = cur.cancel
		delete(s.mountedSettings, surfaceID)
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *sessionsService) handleUIUnmount(_ context.Context, body pluginapi.UIUnmountBody, _ *pluginsdk.Host) error {
	sid := strings.TrimSpace(body.SurfaceID)
	if sid == "" {
		return nil
	}

	var cancel context.CancelFunc
	s.mu.Lock()
	if cur, ok := s.mountedSettings[sid]; ok {
		if body.MountSeq == 0 || cur.MountSeq == 0 || body.MountSeq >= cur.MountSeq {
			delete(s.mountedSettings, sid)
			s.unmountCount++
			if len(s.mountedSettings) == 0 {
				s.settingsActive = false
			}
			cancel = cur.cancel
		}
	}
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}

func (s *sessionsService) surfaceLifecycleSnapshot() (settings int, unmounted uint64) {
	s.mu.Lock()
	settings = len(s.mountedSettings)
	unmounted = s.unmountCount
	s.mu.Unlock()
	return settings, unmounted
}

func mergeCancelContext(parent, surfaceCtx context.Context) (context.Context, func()) {
	if parent == nil {
		parent = context.Background()
	}
	if surfaceCtx == nil {
		return parent, func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(surfaceCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}
