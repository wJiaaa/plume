// once_permit.go 保管用户在浏览器面板点「允许一次」留下的凭据：被拦的操作没有审批卡在等，批准要留到发起方重试时用。
package tools

import (
	"cmp"
	"slices"
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
)

// oncePermitTTL 是「允许一次」的有效时间，与审批卡的等待上限一致；过后用户多半已不记得自己批准过什么。
const oncePermitTTL = 5 * time.Minute

// permitTarget 指明一次批准对谁、对哪个站点或本地文件有效。
type permitTarget struct {
	kind      string // navigation 或 local_file，与 PendingApproval.Kind 一致
	origin    string // 站点 origin，或本地文件的规范路径
	requester string // 被拦的发起方，见 browserOp.requester
}

type oncePermit struct {
	permitTarget
	expiresAt time.Time
}

// requester 返回这次操作由谁发起；同一会话里插件的批准不能被模型或别的插件用掉。
func (op *browserOp) requester() string {
	if op.plugin == nil {
		return webpage.BrowserPluginID
	}
	return "plugin:" + cmp.Or(strings.TrimSpace(op.plugin.Lease.PluginID), op.plugin.GrantNamespace)
}

// grantOncePermit 记下一次「允许一次」。同一目标重复点击只算一次；有审批卡在等的由卡片当场放行，不再另记；
// 云元数据地址每次都要当场确认，不记。
func (t *Toolkit) grantOncePermit(poolSID string, ap PendingApproval) {
	target := permitTarget{kind: ap.Kind, origin: strings.TrimSpace(ap.Origin), requester: ap.blockedBy}
	if target.requester == "" || target.origin == "" {
		return
	}
	if _, _, host, ok := webpage.NormalizeOrigin(target.origin); ok && browserdata.IsCloudMetadataHost(host) {
		return
	}
	now := time.Now()
	t.mutate(func(next *toolkitState) bool {
		st := next.ensureSession(normalizeSessionKey(poolSID))
		st.oncePermits = slices.DeleteFunc(st.oncePermits, func(p oncePermit) bool {
			return p.permitTarget == target || !now.Before(p.expiresAt)
		})
		st.oncePermits = append(st.oncePermits, oncePermit{permitTarget: target, expiresAt: now.Add(oncePermitTTL)})
		return true
	})
	t.clearShortCircuit(poolSID)
}

// useOncePermit 判断这次操作能否凭「允许一次」放行。凭据取出后只留在这次操作里：
// 一次操作会先后核对几次页面，都算同一次；下一次操作要重新批准。
func (t *Toolkit) useOncePermit(op *browserOp, poolSID, kind, origin string) bool {
	target := permitTarget{kind: kind, origin: strings.TrimSpace(origin), requester: op.requester()}
	if slices.Contains(op.permits, target) {
		return true
	}
	now, used := time.Now(), false
	t.mutate(func(next *toolkitState) bool {
		used = false
		st := next.sessions[normalizeSessionKey(poolSID)]
		if st == nil || len(st.oncePermits) == 0 {
			return false
		}
		st.oncePermits = slices.DeleteFunc(st.oncePermits, func(p oncePermit) bool {
			live := now.Before(p.expiresAt)
			used = used || (live && p.permitTarget == target)
			return !live || p.permitTarget == target
		})
		return true
	})
	if used {
		op.permits = append(op.permits, target)
	}
	return used
}
