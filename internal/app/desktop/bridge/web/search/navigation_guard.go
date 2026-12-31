// navigation_guard.go 判断后台页面能去哪里：公网地址校验、搜索引擎域名限制，以及返回正文前对最终主机解析结果的核对。
package search

import (
	"context"
	"net"
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/infra/netguard"
)

const landedHostLookupTimeout = 3 * time.Second

type slotNavPolicy struct {
	allowAnyPublic bool
	engineID       string
	origin         string
}

// publicWebHost 返回公网 http/https 网址的主机名；内网、保留网段与云元数据地址一律不算。
func publicWebHost(rawURL string) (string, bool) {
	_, _, host, ok := webpage.NormalizeOrigin(rawURL)
	if !ok || webpage.IsPrivateOrLoopbackHost(host) || browserdata.IsCloudMetadataHost(host) {
		return "", false
	}
	return host, true
}

func allowSearchSlotNavigation(pol *slotNavPolicy, rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if webpage.IsBlankOrUncommittedURL(trimmed) {
		return true
	}
	host, ok := publicWebHost(trimmed)
	if !ok {
		return false
	}
	if pol == nil || pol.allowAnyPublic {
		return true
	}
	return webpage.IsAllowedEngineHost(pol.engineID, pol.origin, host)
}

// landedOnPublicHost 在返回正文前核对网页最终停留的主机：网页脚本可以自己跳到解析在内网的域名，只看主机名拦不住。
// 放行规则与正常抓取一致，包括本机代理的 Fake-IP。
func (r *Runner) landedOnPublicHost(ctx context.Context, rawURL string) bool {
	host, ok := publicWebHost(rawURL)
	if !ok {
		return false
	}
	lookup := r.deps.LookupIP
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	lookupCtx, cancel := context.WithTimeout(ctx, landedHostLookupTimeout)
	defer cancel()
	addrs, err := lookup(lookupCtx, "ip", strings.TrimRight(host, "."))
	if err != nil {
		// 因为有些网站只能经系统代理访问、本机解析不出来，而渲染降级正是给它们用的，所以解析失败不当成内网。
		return true
	}
	for _, addr := range addrs {
		if netguard.ValidateIP(addr, false) != nil && !netguard.IsAllowedTUNFakeIP(host, addr) {
			return false
		}
	}
	return true
}
