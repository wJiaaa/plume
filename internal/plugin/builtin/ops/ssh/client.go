// client.go 实现纯 Go SSH 连接池与严格 TOFU KnownHosts 指纹核验（首次核对、变更直拒）。
package sshops

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// LiveSession 表示连接池中的一条活跃 SSH 连接及其交互 PTY 通道与监控快照。
type LiveSession struct {
	ID          string
	HostID      string
	HostName    string
	Group       string
	User        string
	Addr        string
	Fingerprint string
	ConnectedAt int64

	mu        sync.RWMutex
	client    *ssh.Client
	pty       *PTYConn
	connected bool
	metrics   MetricsSnapshot
}

// Snapshot 返回脱敏只读会话快照。
func (ls *LiveSession) Snapshot() SessionSnapshot {
	ls.mu.RLock()
	defer ls.mu.RUnlock()
	return SessionSnapshot{
		SessionID:   ls.ID,
		HostID:      ls.HostID,
		Name:        ls.HostName,
		Group:       ls.Group,
		User:        ls.User,
		Addr:        ls.Addr,
		Fingerprint: ls.Fingerprint,
		Connected:   ls.connected,
		ConnectedAt: ls.ConnectedAt,
		Metrics:     ls.metrics,
	}
}

// PTY 返回当前会话绑定的交互终端连接句柄。
func (ls *LiveSession) PTY() *PTYConn {
	ls.mu.RLock()
	defer ls.mu.RUnlock()
	return ls.pty
}

// SetMetrics 更新该连接最近一次监控指标。
func (ls *LiveSession) SetMetrics(m MetricsSnapshot) {
	ls.mu.Lock()
	ls.metrics = m
	ls.mu.Unlock()
}

// OpenSFTP 在当前活跃 SSH 连接上开启 SFTP v3 子系统会话。
func (ls *LiveSession) OpenSFTP(ctx context.Context) (*SFTPClient, error) {
	ls.mu.RLock()
	client, connected := ls.client, ls.connected
	ls.mu.RUnlock()
	if !connected || client == nil {
		return nil, ErrSessionNotFound
	}
	return DialSFTP(ctx, client)
}

func (ls *LiveSession) markDisconnected() {
	ls.mu.Lock()
	ls.connected = false
	ls.mu.Unlock()
}

// Close 关闭 PTY 与底层 SSH TCP 连接。
func (ls *LiveSession) Close() error {
	ls.mu.Lock()
	ls.connected = false
	pty := ls.pty
	client := ls.client
	ls.pty = nil
	ls.client = nil
	ls.mu.Unlock()
	var errs []error
	if pty != nil {
		if err := pty.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if client != nil {
		if err := client.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Pool 管理所有活跃的 SSH 终端会话，并实现严格 TOFU KnownHosts 校验。
type Pool struct {
	mu       sync.RWMutex
	store    *Store
	sessions map[string]*LiveSession
	order    []string
	timeout  time.Duration
}

// NewPool 创建绑定指定加密主机库的 SSH 连接池。
func NewPool(store *Store) *Pool {
	return &Pool{
		store:    store,
		sessions: map[string]*LiveSession{},
		timeout:  15 * time.Second,
	}
}

// ConnectOptions 控制单次 SSH 建连时的 PTY 初始尺寸与可选的未知指纹核验回调。
type ConnectOptions struct {
	Cols          int
	Rows          int
	AcceptUnknown func(addr, keyType, fingerprint string) bool
	DialTimeout   time.Duration
	SkipPTY       bool
	// Ephemeral 为 true 时不将新建连接注册进全局可见连接池（供批量临时执行隔离使用）。
	Ephemeral bool
}

// Connect 根据 hostID 建立严格 TOFU 认证的 SSH 连接及可选 PTY 通道，并在成功后更新最近连接时间。
func (p *Pool) Connect(ctx context.Context, hostID string, opts ConnectOptions) (*LiveSession, error) {
	if p.store == nil {
		return nil, ErrHostNotFound
	}
	h, ok := p.store.getSecretHost(hostID)
	if !ok {
		return nil, ErrHostNotFound
	}
	return p.connectHost(ctx, h, opts)
}

func (p *Pool) connectHost(ctx context.Context, h Host, opts ConnectOptions) (*LiveSession, error) {
	endpoint := h.Endpoint()
	var verifiedFP string
	var cbErr error

	hostKeyCB := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		keyType := key.Type()
		if known, ok := p.store.KnownHost(endpoint); ok {
			if known.Fingerprint != fp {
				cbErr = &HostKeyMismatchError{
					Addr:       endpoint,
					KeyType:    keyType,
					ExpectedFP: known.Fingerprint,
					ActualFP:   fp,
				}
				return cbErr
			}
			verifiedFP = fp
			return nil
		}
		if opts.AcceptUnknown != nil && opts.AcceptUnknown(endpoint, keyType, fp) {
			if err := p.store.TrustHostKeyIfAbsent(endpoint, keyType, fp); err != nil {
				cbErr = err
				return err
			}
			verifiedFP = fp
			return nil
		}
		cbErr = &HostKeyUnknownError{
			Addr:        endpoint,
			KeyType:     keyType,
			Fingerprint: fp,
		}
		return cbErr
	}

	pwd := h.Password
	timeout := opts.DialTimeout
	if timeout <= 0 {
		timeout = p.timeout
	}
	kbdUsed := false
	cfg := &ssh.ClientConfig{
		User: h.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(pwd),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 0 {
					return []string{}, nil
				}
				// 严禁盲发密码：仅允许单轮且唯一非回显提问时回复密码。
				if kbdUsed || len(questions) != 1 || len(echos) != 1 || echos[0] {
					return nil, errors.New("ssh: keyboard-interactive challenge rejected")
				}
				kbdUsed = true
				return []string{pwd}, nil
			}),
		},
		HostKeyCallback: hostKeyCB,
		Timeout:         timeout,
	}

	dialer := net.Dialer{Timeout: timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return nil, fmt.Errorf("ssh: dial %s: %w", endpoint, err)
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, endpoint, cfg)
	if err != nil {
		_ = rawConn.Close()
		if cbErr != nil {
			return nil, cbErr
		}
		return nil, fmt.Errorf("ssh: handshake %s: %w", endpoint, err)
	}
	client := ssh.NewClient(c, chans, reqs)

	var ptyConn *PTYConn
	if !opts.SkipPTY {
		cols, rows := opts.Cols, opts.Rows
		if cols <= 0 {
			cols = 100
		}
		if rows <= 0 {
			rows = 30
		}
		ptyConn, err = openPTYConn(client, cols, rows)
		if err != nil {
			_ = client.Close()
			return nil, err
		}
	}

	ls := &LiveSession{
		ID:          "ssh-" + randomShortHex(),
		HostID:      h.ID,
		HostName:    h.Name,
		Group:       h.Group,
		User:        h.User,
		Addr:        endpoint,
		Fingerprint: verifiedFP,
		ConnectedAt: time.Now().UnixMilli(),
		client:      client,
		pty:         ptyConn,
		connected:   true,
	}

	if !opts.Ephemeral {
		p.mu.Lock()
		p.sessions[ls.ID] = ls
		p.order = append(p.order, ls.ID)
		p.mu.Unlock()
		_ = p.store.TouchConnected(h.ID)
	}
	return ls, nil
}

// Get 按会话 ID 查找活跃连接。
func (p *Pool) Get(sessionID string) (*LiveSession, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ls, ok := p.sessions[sessionID]
	return ls, ok
}

// FindByHostID 查找指定主机当前首个已连接的活跃会话。
func (p *Pool) FindByHostID(hostID string) (*LiveSession, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, id := range p.order {
		if ls := p.sessions[id]; ls != nil && ls.HostID == hostID {
			if ls.Snapshot().Connected {
				return ls, true
			}
		}
	}
	return nil, false
}

// ListSnapshots 按建立顺序返回全部活跃会话的脱敏快照。
func (p *Pool) ListSnapshots() []SessionSnapshot {
	p.mu.RLock()
	ids := slices.Clone(p.order)
	list := make([]*LiveSession, 0, len(ids))
	for _, id := range ids {
		if ls := p.sessions[id]; ls != nil {
			list = append(list, ls)
		}
	}
	p.mu.RUnlock()

	out := make([]SessionSnapshot, 0, len(list))
	for _, ls := range list {
		out = append(out, ls.Snapshot())
	}
	return out
}

// Disconnect 关闭并从连接池移除指定会话。
func (p *Pool) Disconnect(sessionID string) error {
	p.mu.Lock()
	ls := p.sessions[sessionID]
	delete(p.sessions, sessionID)
	p.order = slices.DeleteFunc(p.order, func(id string) bool { return id == sessionID })
	p.mu.Unlock()
	if ls == nil {
		return nil
	}
	return ls.Close()
}

// CloseAll 断开并清理全部活跃 SSH 会话（供插件 Deactivate 调用）。
func (p *Pool) CloseAll() {
	p.mu.Lock()
	all := make([]*LiveSession, 0, len(p.sessions))
	for _, ls := range p.sessions {
		all = append(all, ls)
	}
	p.sessions = map[string]*LiveSession{}
	p.order = nil
	p.mu.Unlock()
	for _, ls := range all {
		_ = ls.Close()
	}
}
