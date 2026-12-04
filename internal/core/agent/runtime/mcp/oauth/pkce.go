// pkce.go 实现 PKCE S256 挑战对生成、随机 state 恒定时间比对与本机环回临时端口授权回调服务器。
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// PKCEPair 保存单次授权流程的验证器与 S256 挑战值。
type PKCEPair struct {
	Verifier  string
	Challenge string
	Method    string
}

// GeneratePKCE 生成符合 RFC 7636 的 S256 PKCE 密钥对。
func GeneratePKCE() (PKCEPair, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return PKCEPair{}, fmt.Errorf("mcp oauth: generate pkce verifier: %w", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCEPair{
		Verifier:  verifier,
		Challenge: challenge,
		Method:    "S256",
	}, nil
}

// GenerateState 生成 24 字节高熵随机 Base64URL 防 CSRF state 参数。
func GenerateState() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("mcp oauth: generate state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// EqualState 使用恒定时间比对检验回调 state 与预期值是否一致，防止时序侧信道泄露。
func EqualState(expected, got string) bool {
	if expected == "" || len(expected) != len(got) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}

// CallbackServer 在 127.0.0.1 临时端口接收 OAuth 浏览器重定向回调。
type CallbackServer struct {
	port   int
	server *http.Server
	ln     net.Listener

	mu      sync.Mutex
	closed  bool
	deliver func(url.Values)
	arrived []url.Values
}

// ListenCallback 启动环回监听；若 preferredPort 非零且被占用则自动退回系统分配临时端口 0。
func ListenCallback(preferredPort int) (*CallbackServer, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferredPort))
	if err != nil && preferredPort != 0 {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return nil, fmt.Errorf("mcp oauth: listen loopback callback: %w", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, errors.New("mcp oauth: unexpected listener addr")
	}

	cs := &CallbackServer{
		port: tcpAddr.Port,
		ln:   ln,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, cs.handleCallback)
	cs.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = cs.server.Serve(ln)
	}()
	return cs, nil
}

// Port 返回实际绑定的本机环回端口号。
func (c *CallbackServer) Port() int {
	return c.port
}

// RedirectURI 返回完整的本机回调地址（http://127.0.0.1:<port>/callback）。
func (c *CallbackServer) RedirectURI() string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", c.port, CallbackPath)
}

func (c *CallbackServer) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	failed := q.Get("error") != ""
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	msg := "登录完成，可以关掉这一页了。<br>Signed in. You can close this tab."
	if failed {
		msg = "登录没有完成，回到 Plume 再试一次。<br>Sign-in did not finish. Go back to Plume and try again."
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Plume</title><body style="font:15px system-ui;margin:4rem;text-align:center">%s</body>`, msg)

	c.mu.Lock()
	fn := c.deliver
	if fn == nil {
		c.arrived = append(c.arrived, q)
	}
	c.mu.Unlock()
	if fn != nil {
		fn(q)
	}
}

// WaitCode 阻塞等待与 expectedState 恒定时间匹配的授权码，忽略无关或旧标签页回调。
func (c *CallbackServer) WaitCode(ctx context.Context, expectedState string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = DefaultLoginTimeout
	}
	type result struct {
		code string
		err  error
	}
	doneCh := make(chan result, 1)
	var once sync.Once
	finish := func(code string, err error) {
		once.Do(func() {
			doneCh <- result{code: code, err: err}
		})
	}

	checkQuery := func(q url.Values) {
		if !EqualState(expectedState, q.Get("state")) {
			return
		}
		if errCode := q.Get("error"); errCode != "" {
			detail := q.Get("error_description")
			if detail == "" {
				detail = errCode
			}
			finish("", &LoginError{Code: LoginErrDenied, Detail: detail})
			return
		}
		code := q.Get("code")
		if code == "" {
			finish("", &LoginError{Code: LoginErrNoCode})
			return
		}
		finish(code, nil)
	}

	c.mu.Lock()
	buffered := c.arrived
	c.arrived = nil
	c.deliver = checkQuery
	c.mu.Unlock()

	for _, q := range buffered {
		checkQuery(q)
	}

	defer func() {
		c.mu.Lock()
		c.deliver = nil
		c.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-doneCh:
		return res.code, res.err
	case <-timer.C:
		return "", &LoginError{Code: LoginErrTimeout}
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close 立即关闭环回回调 HTTP 服务器并释放端口。
func (c *CallbackServer) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	return c.server.Close()
}

func loopbackPortFromClient(info *ClientInfo) int {
	if info == nil || len(info.RedirectURIs) == 0 {
		return 0
	}
	u, err := url.Parse(info.RedirectURIs[0])
	if err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return 0
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}
