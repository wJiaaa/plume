// bridge_media.go 实现 PlumeHost 面向外部 TSX 插件的受控媒体批注桥接 AnnotateMedia
// 及批注结果的 media:// 安全校验与延迟手势刷新。
package tsxhost

import (
	"context"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// AnnotateMedia 在受信任用户交互后拉起宿主受控批注编辑器，仅接收合法 media:// 引用并异步返回
// {status: "saved", mediaRef: "..."} 或 {status: "canceled"}，绝不暴露本地文件路径。
func (b *pluginHostBridge) AnnotateMedia(ctx context.Context, mediaRef string) (MediaAnnotateResult, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return MediaAnnotateResult{Status: "error", Error: "tsx surface closed"}, errors.New("tsx surface closed")
	}
	cleanRef := strings.TrimSpace(mediaRef)
	if !pluginapi.IsSafeMediaRef(cleanRef) {
		return MediaAnnotateResult{Status: "error", Error: "invalid mediaRef"}, errors.New("invalid mediaRef: expected safe media:// reference")
	}
	if !b.rec.consumeTrustedInput() {
		return MediaAnnotateResult{Status: "error", Error: "user gesture required"}, errors.New("user gesture required to annotate media")
	}
	if b.host == nil || b.host.AnnotateMedia == nil {
		return MediaAnnotateResult{Status: "error", Error: "media annotation unavailable"}, errors.New("host media annotation unavailable")
	}
	ch := make(chan MediaAnnotateResult, 1)
	b.rec.annotateMedia(b.host, cleanRef, func(res MediaAnnotateResult) {
		select {
		case ch <- res:
		default:
		}
	})
	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return MediaAnnotateResult{Status: "canceled"}, ctx.Err()
	}
}

func (rec *surfaceRecord) annotateMedia(host *Host, mediaRef string, deliver func(MediaAnnotateResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(MediaAnnotateResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.AnnotateMedia == nil {
		if deliver != nil {
			deliver(MediaAnnotateResult{Status: "error", Error: "media annotation unavailable"})
		}
		return
	}
	pluginID, gen, surfID, sid := "", "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
		sid = rec.currentSessionID()
	}
	host.AnnotateMedia(pluginID, gen, surfID, sid, mediaRef, func(raw MediaAnnotateResult) {
		res := sanitizeMediaAnnotateResult(raw)
		if rec != nil {
			if rec.closed.Load() {
				return
			}
			// 因为用户批注绘制耗时无上界，确认保存本身属于宿主已核验的真实用户交互，
			// 所以仅在保存成功且返回合法 media:// 引用时刷新瞬态激活，取消或失败绝不刷新。
			if res.Status == "saved" && res.MediaRef != "" {
				rec.markTrustedInput()
			}
		}
		if deliver != nil {
			deliver(res)
		}
	})
}

func sanitizeMediaAnnotateResult(raw MediaAnnotateResult) MediaAnnotateResult {
	switch strings.ToLower(strings.TrimSpace(raw.Status)) {
	case "saved":
		ref := strings.TrimSpace(raw.MediaRef)
		if !pluginapi.IsSafeMediaRef(ref) {
			return MediaAnnotateResult{Status: "error", Error: "invalid annotated mediaRef"}
		}
		return MediaAnnotateResult{Status: "saved", MediaRef: ref}
	case "canceled":
		return MediaAnnotateResult{Status: "canceled"}
	default:
		errMsg := strings.TrimSpace(raw.Error)
		if errMsg == "" {
			errMsg = "media annotation failed"
		}
		return MediaAnnotateResult{Status: "error", Error: errMsg}
	}
}
