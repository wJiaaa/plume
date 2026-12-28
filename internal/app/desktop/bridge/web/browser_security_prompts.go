// browser_security_prompts.go 实现内置浏览器会话级自签名证书指纹信任、HTTP Basic/Digest 认证凭据缓存
// 与站点设备权限按需授权（全内存零落盘、零互斥锁，供主标签与弹窗共享并经 SecurityPromptPage 暴露给 UI）。
package web

import (
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
)

// CertErrorPrompt 描述待用户确认的服务器 TLS 证书校验失败信息。
type CertErrorPrompt struct {
	URL         string
	Host        string
	Error       string
	Fingerprint string
}

// AuthPrompt 描述待用户填写凭据的 HTTP Basic/Digest 认证质询信息。
type AuthPrompt struct {
	Host       string
	Port       int
	Realm      string
	Scheme     string
	IsProxy    bool
	FailedOnce bool
}

// PermissionPrompt 描述待用户授权的网页设备或系统能力请求（摄像头、麦克风、定位、通知）。
type PermissionPrompt struct {
	Origin      string
	Permissions []string
}

// SecurityPromptPage 抽象内置浏览器页面的证书信任、HTTP 认证与设备权限交互入口。
// 宿主视图层经此窄接口采样并派发用户决策，避免侵入基础 BrowserPageHandle 接口。
type SecurityPromptPage interface {
	PendingCertError() *CertErrorPrompt
	TrustPendingCertAndReload() bool
	DismissPendingCertError()
	PendingAuthPrompt() *AuthPrompt
	SubmitAuthAndReload(username, password string) bool
	DismissAuthPrompt()
	PendingPermissionPrompt() *PermissionPrompt
	GrantPendingPermission(reload bool) bool
	DenyPendingPermission() bool
}

type browserPageSecurityState struct {
	certErr    *CertErrorPrompt
	authPrompt *AuthPrompt
	permPrompt *PermissionPrompt
}

type cachedAuthEntry struct {
	username string
	password string
	consumed atomic.Bool
}

type permDecision uint8

const (
	permDecisionAsk permDecision = iota
	permDecisionAllow
	permDecisionDeny
)

// browserSecurityStore 保存当前桌面运行期内存态的证书例外、HTTP 认证凭据与站点权限决定。
// 因为禁止在 internal/app/** 任意新增互斥锁，且仅在关闭时全量清空、绝不写盘或打日志，所以统一用 sync.Map 存储。
type browserSecurityStore struct {
	trustedCerts sync.Map // string(host|fp) -> struct{}
	authCreds    sync.Map // string(host|port|realm|proxy) -> *cachedAuthEntry
	sitePerms    sync.Map // string(origin|perm) -> bool
}

func hasPendingSecurityPrompt(h BrowserPageHandle) bool {
	sp, ok := h.(SecurityPromptPage)
	if !ok || sp == nil {
		return false
	}
	return sp.PendingCertError() != nil || sp.PendingAuthPrompt() != nil || sp.PendingPermissionPrompt() != nil
}

func (s *browserSecurityStore) clear() {
	if s == nil {
		return
	}
	clearSyncMap(&s.trustedCerts)
	clearSyncMap(&s.authCreds)
	clearSyncMap(&s.sitePerms)
}

func clearSyncMap(m *sync.Map) {
	m.Range(func(k, _ any) bool {
		m.Delete(k)
		return true
	})
}

func (s *browserSecurityStore) trustCert(host, fingerprint string) bool {
	if s == nil {
		return false
	}
	key := certTrustKey(host, fingerprint)
	if key == "" {
		return false
	}
	s.trustedCerts.Store(key, struct{}{})
	return true
}

func (s *browserSecurityStore) isCertTrusted(host, fingerprint string) bool {
	if s == nil {
		return false
	}
	key := certTrustKey(host, fingerprint)
	if key == "" {
		return false
	}
	_, ok := s.trustedCerts.Load(key)
	return ok
}

func (s *browserSecurityStore) storeAuthCred(key, username, password string) {
	if s == nil || key == "" {
		return
	}
	s.authCreds.Store(key, &cachedAuthEntry{
		username: username,
		password: password,
	})
}

// consumeAuthCred 原子消费一次待提交凭据：首轮返回 (cred, true, false)，
// 若服务器拒收后再次询问则清除失效凭据并返回 (zero, false, true) 防止无限重试死循环。
func (s *browserSecurityStore) consumeAuthCred(key string) (resp mygo.AuthResponse, ok bool, rejectedPreviously bool) {
	if s == nil || key == "" {
		return mygo.AuthResponse{}, false, false
	}
	raw, exists := s.authCreds.Load(key)
	if !exists {
		return mygo.AuthResponse{}, false, false
	}
	entry, valid := raw.(*cachedAuthEntry)
	if !valid || entry == nil {
		s.authCreds.Delete(key)
		return mygo.AuthResponse{}, false, false
	}
	if entry.consumed.CompareAndSwap(false, true) {
		return mygo.AuthResponse{Username: entry.username, Password: entry.password}, true, false
	}
	s.authCreds.Delete(key)
	return mygo.AuthResponse{}, false, true
}

func (s *browserSecurityStore) setPermissions(origin string, perms []string, allow bool) {
	if s == nil {
		return
	}
	for _, perm := range perms {
		if key := sitePermKey(origin, perm); key != "" {
			s.sitePerms.Store(key, allow)
		}
	}
}

func (s *browserSecurityStore) checkPermissions(origin string, perms []string) permDecision {
	if s == nil || len(perms) == 0 {
		return permDecisionDeny
	}
	allAllowed := true
	for _, perm := range perms {
		key := sitePermKey(origin, perm)
		if key == "" {
			return permDecisionDeny
		}
		raw, exists := s.sitePerms.Load(key)
		if !exists {
			allAllowed = false
			continue
		}
		allowed, _ := raw.(bool)
		if !allowed {
			return permDecisionDeny
		}
	}
	if allAllowed {
		return permDecisionAllow
	}
	return permDecisionAsk
}

type securityChallengePage interface {
	SetCertificateErrorHandler(fn func(e mygo.CertificateError) bool)
	SetAuthHandler(fn func(req mygo.AuthRequest) mygo.AuthResponse)
}

func (d *MyGoDriver) wirePopupSecurityHandlers(pg any) {
	if d == nil || pg == nil {
		return
	}
	if sc, ok := pg.(securityChallengePage); ok && sc != nil {
		sc.SetCertificateErrorHandler(func(e mygo.CertificateError) bool {
			host := resolveCertErrorHost(e)
			return d.securityPrompts.isCertTrusted(host, certFingerprintHex(e.Certificate))
		})
		sc.SetAuthHandler(func(req mygo.AuthRequest) mygo.AuthResponse {
			key := authPromptKey(req.Host, req.Port, req.Realm, req.IsProxy)
			resp, ok, _ := d.securityPrompts.consumeAuthCred(key)
			if ok {
				return resp
			}
			return mygo.AuthResponse{}
		})
	}
	if permPage, ok := pg.(interface {
		SetPermissionHandler(fn func(req mygo.PermissionRequest) bool)
	}); ok && permPage != nil {
		permPage.SetPermissionHandler(func(req mygo.PermissionRequest) bool {
			origin := strings.ToLower(strings.TrimSpace(req.Origin))
			perms := normalizePermissionKinds(req.Permissions)
			if origin == "" || len(perms) == 0 {
				return false
			}
			return d.securityPrompts.checkPermissions(origin, perms) == permDecisionAllow
		})
	}
}

func (p *browserPage) wireSecurityHandlers(pg *mygo.Page) {
	if p == nil || pg == nil {
		return
	}
	pg.SetPermissionHandler(p.handlePermissionRequest)
	pg.SetCertificateErrorHandler(p.handleCertificateError)
	pg.SetAuthHandler(p.handleAuthRequest)
}

func (p *browserPage) securityStore() *browserSecurityStore {
	if p == nil || p.driver == nil {
		return nil
	}
	return &p.driver.securityPrompts
}

func cloneSecurityState(src *browserPageSecurityState) *browserPageSecurityState {
	if src == nil {
		return &browserPageSecurityState{}
	}
	cp := &browserPageSecurityState{}
	if src.certErr != nil {
		c := *src.certErr
		cp.certErr = &c
	}
	if src.authPrompt != nil {
		a := *src.authPrompt
		cp.authPrompt = &a
	}
	if src.permPrompt != nil {
		pr := *src.permPrompt
		pr.Permissions = append([]string(nil), src.permPrompt.Permissions...)
		cp.permPrompt = &pr
	}
	return cp
}

func compactSecurityState(sec *browserPageSecurityState) *browserPageSecurityState {
	if sec == nil || (sec.certErr == nil && sec.authPrompt == nil && sec.permPrompt == nil) {
		return nil
	}
	return sec
}

// resetNavErrorState 清理已提交导航的加载错误与过期的安全提示。
// 当 nextURL 为空（显式重载或新导航开始）时全量复位；当 nextURL 非空（WebKit didCommitNavigation）时：
// - 因为 HTTP 401 响应体会紧随认证质询之后触发同主机 OnDidNavigate，所以同 host:port 与代理质询必须保留 authPrompt；
// - 导航成功提交至 certErr.Host 或切离原站点时清理 certErr；切离原 origin 时清理 permPrompt。
func resetNavErrorState(s *browserPageState, nextURL string) {
	s.loadError = ""
	s.loadErrorURL = ""
	if s.sec == nil {
		return
	}
	trimmed := strings.TrimSpace(nextURL)
	if trimmed == "" {
		s.sec = nil
		return
	}
	nextSec := cloneSecurityState(s.sec)
	nextOrigin := pageOriginKey(trimmed)
	nextHost := ""
	if parsed, err := url.Parse(trimmed); err == nil {
		nextHost = strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	}
	if nextSec.certErr != nil {
		sameHost := nextHost != "" && strings.EqualFold(nextHost, strings.TrimSpace(nextSec.certErr.Host))
		diffOrigin := nextOrigin != "" && s.lastURL != "" && !strings.EqualFold(nextOrigin, pageOriginKey(s.lastURL))
		if sameHost || diffOrigin {
			nextSec.certErr = nil
		}
	}
	if nextSec.authPrompt != nil && !nextSec.authPrompt.IsProxy {
		if !sameAuthTarget(nextSec.authPrompt.Host, nextSec.authPrompt.Port, trimmed) {
			nextSec.authPrompt = nil
		}
	}
	if nextSec.permPrompt != nil && nextOrigin != "" && !strings.EqualFold(nextOrigin, strings.TrimSpace(nextSec.permPrompt.Origin)) {
		nextSec.permPrompt = nil
	}
	s.sec = compactSecurityState(nextSec)
}

func (p *browserPage) handleCertificateError(e mygo.CertificateError) bool {
	if p == nil || p.closed.Load() {
		return false
	}
	host := resolveCertErrorHost(e)
	if host == "" {
		return false
	}
	fp := certFingerprintHex(e.Certificate)
	if p.securityStore().isCertTrusted(host, fp) {
		p.updateState(func(s *browserPageState) {
			if s.sec == nil || s.sec.certErr == nil {
				return
			}
			next := cloneSecurityState(s.sec)
			next.certErr = nil
			s.sec = compactSecurityState(next)
		})
		return true
	}
	prompt := &CertErrorPrompt{
		URL:         strings.TrimSpace(e.URL),
		Host:        host,
		Error:       strings.TrimSpace(e.Error),
		Fingerprint: fp,
	}
	p.updateState(func(s *browserPageState) {
		next := cloneSecurityState(s.sec)
		next.certErr = prompt
		s.sec = next
	})
	p.notifyUI()
	return false
}

func (p *browserPage) handleAuthRequest(req mygo.AuthRequest) mygo.AuthResponse {
	if p == nil || p.closed.Load() {
		return mygo.AuthResponse{}
	}
	host := strings.TrimSpace(req.Host)
	if host == "" {
		return mygo.AuthResponse{}
	}
	key := authPromptKey(host, req.Port, req.Realm, req.IsProxy)
	resp, ok, rejected := p.securityStore().consumeAuthCred(key)
	if ok {
		p.updateState(func(s *browserPageState) {
			if s.sec == nil || s.sec.authPrompt == nil {
				return
			}
			next := cloneSecurityState(s.sec)
			next.authPrompt = nil
			s.sec = compactSecurityState(next)
		})
		return resp
	}
	prompt := &AuthPrompt{
		Host:       host,
		Port:       req.Port,
		Realm:      strings.TrimSpace(req.Realm),
		Scheme:     strings.ToLower(strings.TrimSpace(req.Scheme)),
		IsProxy:    req.IsProxy,
		FailedOnce: rejected,
	}
	p.updateState(func(s *browserPageState) {
		next := cloneSecurityState(s.sec)
		next.authPrompt = prompt
		s.sec = next
	})
	p.notifyUI()
	return mygo.AuthResponse{}
}

func (p *browserPage) handlePermissionRequest(req mygo.PermissionRequest) bool {
	if p == nil || p.closed.Load() {
		return false
	}
	// Agent 操控态绝不静默授予摄像头/麦克风/定位/通知权限。
	if p.loadState().agentMode {
		return false
	}
	origin := strings.ToLower(strings.TrimSpace(req.Origin))
	perms := normalizePermissionKinds(req.Permissions)
	if origin == "" || len(perms) == 0 {
		return false
	}
	switch p.securityStore().checkPermissions(origin, perms) {
	case permDecisionAllow:
		return true
	case permDecisionDeny:
		return false
	default:
		prompt := &PermissionPrompt{
			Origin:      origin,
			Permissions: perms,
		}
		p.updateState(func(s *browserPageState) {
			next := cloneSecurityState(s.sec)
			next.permPrompt = prompt
			s.sec = next
		})
		p.notifyUI()
		return false
	}
}

// PendingCertError 返回当前页面待用户决定的自签名/不可信 TLS 证书错误副本。
func (p *browserPage) PendingCertError() *CertErrorPrompt {
	if p == nil || p.closed.Load() {
		return nil
	}
	sec := p.loadState().sec
	if sec == nil || sec.certErr == nil {
		return nil
	}
	cp := *sec.certErr
	return &cp
}

// TrustPendingCertAndReload 将当前挂起证书的精确指纹记入本会话信任表并重新加载页面。
func (p *browserPage) TrustPendingCertAndReload() bool {
	cur := p.PendingCertError()
	if cur == nil || cur.Host == "" {
		return false
	}
	if !p.securityStore().trustCert(cur.Host, cur.Fingerprint) {
		return false
	}
	p.updateState(func(s *browserPageState) {
		s.loadError = ""
		s.loadErrorURL = ""
		if s.sec != nil {
			next := cloneSecurityState(s.sec)
			next.certErr = nil
			s.sec = compactSecurityState(next)
		}
	})
	p.reloadForSecurityAction(cur.URL)
	return true
}

// DismissPendingCertError 关闭当前页面的证书信任提示而不授予信任。
func (p *browserPage) DismissPendingCertError() {
	if p == nil || p.closed.Load() {
		return
	}
	p.updateState(func(s *browserPageState) {
		if s.sec == nil || s.sec.certErr == nil {
			return
		}
		next := cloneSecurityState(s.sec)
		next.certErr = nil
		s.sec = compactSecurityState(next)
	})
	p.notifyUI()
}

// PendingAuthPrompt 返回当前页面待用户填写凭据的 HTTP 认证质询副本。
func (p *browserPage) PendingAuthPrompt() *AuthPrompt {
	if p == nil || p.closed.Load() {
		return nil
	}
	sec := p.loadState().sec
	if sec == nil || sec.authPrompt == nil {
		return nil
	}
	cp := *sec.authPrompt
	return &cp
}

// SubmitAuthAndReload 缓存用户提交的会话级 HTTP 认证凭据并立即重新加载页面完成认证。
func (p *browserPage) SubmitAuthAndReload(username, password string) bool {
	cur := p.PendingAuthPrompt()
	if cur == nil || (username == "" && password == "") {
		return false
	}
	key := authPromptKey(cur.Host, cur.Port, cur.Realm, cur.IsProxy)
	p.securityStore().storeAuthCred(key, username, password)
	p.updateState(func(s *browserPageState) {
		s.loadError = ""
		s.loadErrorURL = ""
		if s.sec != nil {
			next := cloneSecurityState(s.sec)
			next.authPrompt = nil
			s.sec = compactSecurityState(next)
		}
	})
	p.reloadForSecurityAction("")
	return true
}

// DismissAuthPrompt 关闭当前页面的 HTTP 认证登录条。
func (p *browserPage) DismissAuthPrompt() {
	if p == nil || p.closed.Load() {
		return
	}
	p.updateState(func(s *browserPageState) {
		if s.sec == nil || s.sec.authPrompt == nil {
			return
		}
		next := cloneSecurityState(s.sec)
		next.authPrompt = nil
		s.sec = compactSecurityState(next)
	})
	p.notifyUI()
}

// PendingPermissionPrompt 返回当前页面待用户决定的设备/通知权限请求副本。
func (p *browserPage) PendingPermissionPrompt() *PermissionPrompt {
	if p == nil || p.closed.Load() {
		return nil
	}
	sec := p.loadState().sec
	if sec == nil || sec.permPrompt == nil {
		return nil
	}
	cp := *sec.permPrompt
	cp.Permissions = append([]string(nil), sec.permPrompt.Permissions...)
	return &cp
}

// GrantPendingPermission 为当前来源站点授予挂起的设备权限；reload 为 true 时同步刷新页面立即生效。
func (p *browserPage) GrantPendingPermission(reload bool) bool {
	cur := p.PendingPermissionPrompt()
	if cur == nil || cur.Origin == "" || len(cur.Permissions) == 0 {
		return false
	}
	p.securityStore().setPermissions(cur.Origin, cur.Permissions, true)
	p.updateState(func(s *browserPageState) {
		if s.sec == nil || s.sec.permPrompt == nil {
			return
		}
		next := cloneSecurityState(s.sec)
		next.permPrompt = nil
		s.sec = compactSecurityState(next)
	})
	if reload {
		p.reloadForSecurityAction("")
		return true
	}
	p.notifyUI()
	return true
}

// DenyPendingPermission 拒绝当前来源站点挂起的设备权限并记住本会话拒绝决定，避免重复弹窗。
func (p *browserPage) DenyPendingPermission() bool {
	cur := p.PendingPermissionPrompt()
	if cur == nil || cur.Origin == "" || len(cur.Permissions) == 0 {
		return false
	}
	p.securityStore().setPermissions(cur.Origin, cur.Permissions, false)
	p.updateState(func(s *browserPageState) {
		if s.sec == nil || s.sec.permPrompt == nil {
			return
		}
		next := cloneSecurityState(s.sec)
		next.permPrompt = nil
		s.sec = compactSecurityState(next)
	})
	p.notifyUI()
	return true
}

func (p *browserPage) reloadForSecurityAction(fallbackURL string) {
	if p == nil || p.closed.Load() {
		return
	}
	st := p.loadState()
	pg := p.activePage()
	if pg == nil {
		p.notifyUI()
		return
	}
	p.updateState(func(s *browserPageState) {
		s.loading = true
		resetLoadState(s)
	})
	// 首次导航在 TLS 握手期即失败时 pg.URL() 仍可能是 about:blank，须按失败 URL 或目标 URL 重新发起 LoadURL。
	if !isBlankOrUncommittedURL(pg.URL()) {
		pg.Reload()
	} else if target := firstNonEmptyString(st.loadErrorURL, firstNonEmptyString(fallbackURL, st.lastURL)); target != "" {
		// LoadURL 失败时会由 WebView 经 OnDidFailLoad 回写错误态，此处按失败记录兜底。
		if err := pg.LoadURL(target); err != nil {
			p.updateState(func(s *browserPageState) {
				s.loading = false
				s.loadError = err.Error()
				s.loadErrorURL = target
			})
		}
	} else {
		pg.Reload()
	}
	p.notifyUI()
}
