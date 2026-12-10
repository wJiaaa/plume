// ssh_net_tools_test.go 使用环回真实 SSH/SFTP 测试服务端验证 TOFU 指纹拒连、PTYConn、SFTP、监控失焦暂停、批量核验与 ssh_run 强制审批。
package sshops

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"plume/internal/core/agent"
)

type testSSHServer struct {
	addr     string
	signer   ssh.Signer
	fp       string
	ln       net.Listener
	mu       sync.Mutex
	sftpRoot string
	resized  chan [2]int
	execFn   func(cmd string) (string, int, time.Duration)
}

func startTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	srv := &testSSHServer{
		signer:   signer,
		fp:       ssh.FingerprintSHA256(signer.PublicKey()),
		sftpRoot: t.TempDir(),
		resized:  make(chan [2]int, 8),
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.ln = ln
	srv.addr = ln.Addr().String()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.handleConn(conn, cfg)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return srv
}

func (s *testSSHServer) rotateHostKey(t *testing.T) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.signer = signer
	s.fp = ssh.FingerprintSHA256(signer.PublicKey())
	s.mu.Unlock()
}

func (s *testSSHServer) handleConn(raw net.Conn, baseCfg *ssh.ServerConfig) {
	s.mu.Lock()
	signer := s.signer
	s.mu.Unlock()
	cfg := &ssh.ServerConfig{PasswordCallback: baseCfg.PasswordCallback}
	cfg.AddHostKey(signer)
	sc, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := newChan.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, requests)
	}
}

func (s *testSSHServer) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			_ = req.Reply(true, nil)
		case "window-change":
			if len(req.Payload) >= 8 {
				cols := int(binary.BigEndian.Uint32(req.Payload[0:4]))
				rows := int(binary.BigEndian.Uint32(req.Payload[4:8]))
				select {
				case s.resized <- [2]int{cols, rows}:
				default:
				}
			}
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			go func() {
				buf := make([]byte, 256)
				for {
					n, err := ch.Read(buf)
					if n > 0 {
						_, _ = ch.Write([]byte("echo:" + string(buf[:n])))
					}
					if err != nil {
						return
					}
				}
			}()
		case "exec":
			var p struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &p)
			_ = req.Reply(true, nil)
			go func(cmd string) {
				out, code := "ran:"+cmd, 0
				if s.execFn != nil {
					var delay time.Duration
					out, code, delay = s.execFn(cmd)
					if delay > 0 {
						// C 类保留：模拟远端 SSH 慢命令的真实执行耗时，以验证命令超时控制。
						time.Sleep(delay)
					}
				}
				_, _ = ch.Write([]byte(out))
				var status [4]byte
				binary.BigEndian.PutUint32(status[:], uint32(code))
				_, _ = ch.SendRequest("exit-status", false, status[:])
				_ = ch.Close()
			}(p.Command)
		case "subsystem":
			var p struct{ Name string }
			_ = ssh.Unmarshal(req.Payload, &p)
			if p.Name == "sftp" {
				_ = req.Reply(true, nil)
				serveMiniSFTP(ch, s.sftpRoot)
				return
			}
			_ = req.Reply(false, nil)
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func TestTOFUHostKeyPTYResizeAndSFTP(t *testing.T) {
	srv := startTestSSHServer(t, "s3cr3t")
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)

	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := st.Upsert(HostInput{Name: "srv1", Address: host, Port: port, User: "ops", Password: "s3cr3t"})
	if err != nil {
		t.Fatal(err)
	}
	pool := NewPool(st)
	defer pool.CloseAll()

	// 1. 首次连接未信任 -> 必须拦截返回 HostKeyUnknownError。
	ctx := context.Background()
	_, err = pool.Connect(ctx, pub.ID, ConnectOptions{})
	var unk *HostKeyUnknownError
	if !errors.As(err, &unk) || unk.Fingerprint != srv.fp {
		t.Fatalf("首次连接应返回 HostKeyUnknownError 且含指纹 %s，got=%v", srv.fp, err)
	}

	// 2. 用户核对信任后连接成功，验证 PTY 读写与 Resize。
	ls, err := pool.Connect(ctx, pub.ID, ConnectOptions{
		Cols: 80, Rows: 24,
		AcceptUnknown: func(_, _, fp string) bool { return fp == srv.fp },
	})
	if err != nil {
		t.Fatalf("信任指纹后建连失败: %v", err)
	}
	if _, err := ls.PTY().Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := ls.PTY().Read(buf)
	if err != nil || string(buf[:n]) != "echo:ping" {
		t.Fatalf("PTY 读写异常: n=%d out=%q err=%v", n, string(buf[:n]), err)
	}
	if err := ls.PTY().Resize(120, 40); err != nil {
		t.Fatalf("PTY Resize 失败: %v", err)
	}
	select {
	case sz := <-srv.resized:
		if sz != [2]int{120, 40} {
			t.Fatalf("WindowChange 参数期望 [120 40]，got=%v", sz)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 WindowChange 超时")
	}

	// 3. 验证 SFTP v3：家目录、禁传文件夹、上传覆盖、列目录、下载重名加序号、重命名、仅删空目录拒绝非空目录。
	sftpCli, err := ls.OpenSFTP(ctx)
	if err != nil {
		t.Fatalf("OpenSFTP 失败: %v", err)
	}
	defer sftpCli.Close()

	home, err := sftpCli.HomeDir(ctx)
	if err != nil || home != "/" {
		t.Fatalf("HomeDir 期望 /，got=%q err=%v", home, err)
	}
	localDir := t.TempDir()
	if _, err := sftpCli.UploadFile(ctx, localDir, "/", nil); !errors.Is(err, ErrFolderUploadBlocked) {
		t.Fatalf("上传文件夹应返回 ErrFolderUploadBlocked，got=%v", err)
	}
	localFile := filepath.Join(localDir, "hello.txt")
	_ = os.WriteFile(localFile, []byte("v1"), 0o600)
	if _, err := sftpCli.UploadFile(ctx, localFile, "/", nil); err != nil {
		t.Fatalf("首次上传失败: %v", err)
	}
	_ = os.WriteFile(localFile, []byte("v2-overwritten"), 0o600)
	if _, err := sftpCli.UploadFile(ctx, localFile, "/", nil); err != nil {
		t.Fatalf("覆盖上传失败: %v", err)
	}
	dlDir := t.TempDir()
	p1, err := sftpCli.DownloadFile(ctx, "/hello.txt", dlDir, nil)
	if err != nil {
		t.Fatalf("首次下载失败: %v", err)
	}
	p2, err := sftpCli.DownloadFile(ctx, "/hello.txt", dlDir, nil)
	if err != nil {
		t.Fatalf("重名二次下载失败: %v", err)
	}
	if filepath.Base(p1) != "hello.txt" || filepath.Base(p2) != "hello (1).txt" {
		t.Fatalf("下载重名应自动加序号: p1=%s p2=%s", p1, p2)
	}
	gotBody, _ := os.ReadFile(p2)
	if string(gotBody) != "v2-overwritten" {
		t.Fatalf("下载内容期望 v2-overwritten，got=%q", string(gotBody))
	}
	if err := sftpCli.Rename(ctx, "/hello.txt", "/hello-renamed.txt"); err != nil {
		t.Fatalf("Rename 失败: %v", err)
	}
	// 非空目录删除必须拒绝，空目录与文件允许删除。
	_ = os.MkdirAll(filepath.Join(srv.sftpRoot, "nonempty"), 0o755)
	_ = os.WriteFile(filepath.Join(srv.sftpRoot, "nonempty", "a.txt"), []byte("x"), 0o600)
	_ = os.MkdirAll(filepath.Join(srv.sftpRoot, "emptydir"), 0o755)
	if err := sftpCli.Delete(ctx, "/nonempty", true); !errors.Is(err, ErrNotEmptyDir) {
		t.Fatalf("非空目录应拒绝删除并返回 ErrNotEmptyDir，got=%v", err)
	}
	if err := sftpCli.Delete(ctx, "/emptydir", true); err != nil {
		t.Fatalf("空目录删除失败: %v", err)
	}
	if err := sftpCli.Delete(ctx, "/hello-renamed.txt", false); err != nil {
		t.Fatalf("文件删除失败: %v", err)
	}
	// 验证 SFTP 支持 ctx 取消。
	cancelCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if _, err := sftpCli.ListDir(cancelCtx, "/"); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 ctx 调用 SFTP 应返回 context.Canceled，got=%v", err)
	}

	// 4. 服务端轮换公钥 -> 指纹变更必须直接拒绝连接。
	srv.rotateHostKey(t)
	_, err = pool.Connect(ctx, pub.ID, ConnectOptions{})
	var mis *HostKeyMismatchError
	if !errors.As(err, &mis) {
		t.Fatalf("指纹变更必须返回 HostKeyMismatchError，got=%v", err)
	}
}

func TestBatchIdentityCheckMetricsPauseAndMandatoryRunApproval(t *testing.T) {
	srv := startTestSSHServer(t, "pw")
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)

	st, _ := OpenStore(t.TempDir())
	pub, _ := st.Upsert(HostInput{Name: "web1", Address: host, Port: port, User: "ops", Password: "pw"})
	_ = st.TrustHostKey(srv.addr, "ssh-ed25519", srv.fp)
	pool := NewPool(st)
	defer pool.CloseAll()

	ctx := context.Background()
	ls, err := pool.Connect(ctx, pub.ID, ConnectOptions{SkipPTY: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 监控轮询失焦暂停测试：active=false 时完全不发包。
	var sampleCalls atomic.Int32
	poller := NewMetricsPoller(20*time.Millisecond, nil)
	poller.SetTarget(probeMetricsExec{id: ls.ID, calls: &sampleCalls})
	poller.SetActive(false)
	poller.PollOnce(ctx)
	if sampleCalls.Load() != 0 {
		t.Fatalf("失焦状态不应发包，got=%d", sampleCalls.Load())
	}
	poller.SetActive(true)
	poller.PollOnce(ctx)
	if sampleCalls.Load() != 1 {
		t.Fatalf("聚焦状态应采样 1 次，got=%d", sampleCalls.Load())
	}

	// 2. 批量执行二次核验：确认后修改主机指纹/用户名必须中止执行。
	snap, err := PrepareBatchSnapshot(st, pool, []string{pub.ID}, "uptime")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Upsert(HostInput{ID: pub.ID, Name: "web1", Address: host, Port: port, User: "changed-user"})
	batchRes := ExecuteBatch(ctx, st, pool, snap, 5*time.Second)
	if len(batchRes) != 1 || batchRes[0].Status != "aborted" {
		t.Fatalf("目标账号变更后批量执行必须中止，got=%+v", batchRes)
	}
	// 恢复账号
	_, _ = st.Upsert(HostInput{ID: pub.ID, Name: "web1", Address: host, Port: port, User: "ops"})

	// 3. ssh_run 强制审批不可绕过（即使 PermissionFull 也必须阻塞等待审批卡）+ 改命令回告 + 超限标「未知」。
	gate := NewApprovalGate(nil)
	runTool := NewRunTool(st, pool, gate).(*sshRunTool)
	runTool.outputLimit = 24
	srv.execFn = func(cmd string) (string, int, time.Duration) {
		if strings.Contains(cmd, "huge") {
			return strings.Repeat("A", 100), 0, 0
		}
		return "executed:" + cmd, 0, 0
	}

	tc := &agent.ToolContext{
		SessionID:  "ops-chat-1",
		Permission: agent.PermissionFull, // 完全访问档也绝不可绕过！
	}
	doneCh := make(chan agent.ToolOutput, 1)
	go func() {
		rawIn, _ := json.Marshal(map[string]any{"session_id": ls.ID, "command": "rm -rf /tmp/foo"})
		doneCh <- runTool.Execute(ctx, tc, rawIn)
	}()

	// 等待审批入队并修改命令批准。
	var pending []ApprovalRequest
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		pending = gate.Pending()
		if len(pending) == 1 {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("即使 PermissionFull，ssh_run 也必须弹出强制审批，got pending=%d", len(pending))
		}
	}
	gate.Resolve(pending[0].ID, ApprovalDecision{Approved: true, EditedCommand: "ls /tmp"})
	out := <-doneCh
	if out.IsError || !strings.Contains(out.Content, "ls /tmp") || !strings.Contains(out.Content, "executed:ls /tmp") {
		t.Fatalf("改写命令后应执行修改版本并回告实际执行命令，got=%+v", out)
	}

	// 4. 输出超限 -> 状态必须标为 unknown 且禁止自动重试。
	approveNext := func(onPending func(ApprovalRequest)) (stop func()) {
		done := make(chan struct{})
		go func() {
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			dl := time.After(3 * time.Second)
			for {
				if list := gate.Pending(); len(list) == 1 {
					onPending(list[0])
					return
				}
				select {
				case <-done:
					return
				case <-dl:
					return
				case <-tick.C:
				}
			}
		}()
		return func() { close(done) }
	}
	stopHuge := approveNext(func(req ApprovalRequest) {
		gate.Resolve(req.ID, ApprovalDecision{Approved: true})
	})
	rawHuge, _ := json.Marshal(map[string]any{"session_id": ls.ID, "command": "cat huge"})
	outHuge := runTool.Execute(ctx, tc, rawHuge)
	stopHuge()
	if outHuge.Status != "unknown" || !strings.Contains(outHuge.Content, "UNKNOWN") {
		t.Fatalf("输出超限必须标记为 unknown 并提示禁自动重试，got=%+v", outHuge)
	}

	// 4b. 批准后发前再次核验身份/指纹：审批期间若目标主机指纹被篡改，必须中止不执行。
	stopTamper := approveNext(func(req ApprovalRequest) {
		_ = st.TrustHostKey(srv.addr, "ssh-ed25519", "SHA256:tampered-fp")
		gate.Resolve(req.ID, ApprovalDecision{Approved: true})
	})
	rawTamper, _ := json.Marshal(map[string]any{"session_id": ls.ID, "command": "whoami"})
	outTamper := runTool.Execute(ctx, tc, rawTamper)
	stopTamper()
	if outTamper.Status != "denied" || !outTamper.IsError {
		t.Fatalf("批准后指纹变更必须发前中止并拒绝执行，got=%+v", outTamper)
	}
	_ = st.TrustHostKey(srv.addr, "ssh-ed25519", srv.fp)

	// 5. ssh_sessions 输出严禁包含密码。
	sessTool := NewSessionsTool(st, pool)
	sessOut := sessTool.Execute(ctx, tc, json.RawMessage(`{}`))
	if strings.Contains(sessOut.Content, `"password"`) || strings.Contains(sessOut.Content, `"pw"`) {
		t.Fatalf("ssh_sessions 不得泄露密码: %s", sessOut.Content)
	}
}

type probeMetricsExec struct {
	id    string
	calls *atomic.Int32
}

func (p probeMetricsExec) SessionID() string { return p.id }
func (p probeMetricsExec) Sample(_ context.Context, _ string) (string, error) {
	p.calls.Add(1)
	return "__CPU__\ncpu 100 0 50 850 0\n__MEM__\nMemTotal: 1000 kB\nMemAvailable: 400 kB\n__DISK__\n/dev/sda 1000 300 700 30% /\n__NET__\neth0: 1024 0 0 0 0 0 0 0 2048 0 0 0 0 0 0 0\n", nil
}

// serveMiniSFTP 在单测环回 SSH 通道内提供轻量 SFTP v3 服务端（支持 REALPATH/OPEN/READ/WRITE/CLOSE/OPENDIR/READDIR/RENAME/REMOVE/RMDIR）。
func serveMiniSFTP(rw io.ReadWriteCloser, root string) {
	defer rw.Close()
	handles := map[string]any{}
	dirDone := map[string]bool{}
	nextH := 1
	sendPkt := func(pkt []byte) {
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(pkt)))
		_, _ = rw.Write(hdr[:])
		_, _ = rw.Write(pkt)
	}
	sendStatus := func(id, code uint32, msg string) {
		var b []byte
		b = append(b, fxpStatus)
		b = binary.BigEndian.AppendUint32(b, id)
		b = binary.BigEndian.AppendUint32(b, code)
		b = appendStr(b, msg)
		b = appendStr(b, "en")
		sendPkt(b)
	}
	resolve := func(p string) string {
		clean := path.Clean("/" + strings.TrimPrefix(p, "."))
		return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	}
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(rw, hdr[:]); err != nil {
			return
		}
		pkt := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(rw, pkt); err != nil {
			return
		}
		if pkt[0] == fxpInit {
			var b [5]byte
			b[0] = fxpVersion
			binary.BigEndian.PutUint32(b[1:5], 3)
			sendPkt(b[:])
			continue
		}
		id := binary.BigEndian.Uint32(pkt[1:5])
		body := pkt[5:]
		switch pkt[0] {
		case fxpRealpath:
			var b []byte
			b = append(b, fxpName)
			b = binary.BigEndian.AppendUint32(b, id)
			b = binary.BigEndian.AppendUint32(b, 1)
			b = appendStr(b, "/")
			b = appendStr(b, "/")
			b = binary.BigEndian.AppendUint32(b, 0)
			sendPkt(b)
		case fxpOpen:
			pB, off, _ := readBytes(body, 0)
			flags := binary.BigEndian.Uint32(body[off : off+4])
			osFlags := os.O_RDONLY
			if flags&fxfWrite != 0 {
				osFlags = os.O_RDWR | os.O_CREATE | os.O_TRUNC
			}
			f, err := os.OpenFile(resolve(string(pB)), osFlags, 0o644)
			if err != nil {
				sendStatus(id, fxFailure, err.Error())
				continue
			}
			h := strconv.Itoa(nextH)
			nextH++
			handles[h] = f
			var b []byte
			b = append(b, fxpHandle)
			b = binary.BigEndian.AppendUint32(b, id)
			b = appendStr(b, h)
			sendPkt(b)
		case fxpWrite:
			hB, off, _ := readBytes(body, 0)
			fileOff := int64(binary.BigEndian.Uint64(body[off : off+8]))
			data, _, _ := readBytes(body, off+8)
			f := handles[string(hB)].(*os.File)
			if _, err := f.WriteAt(data, fileOff); err != nil {
				sendStatus(id, fxFailure, err.Error())
			} else {
				sendStatus(id, fxOK, "ok")
			}
		case fxpRead:
			hB, off, _ := readBytes(body, 0)
			fileOff := int64(binary.BigEndian.Uint64(body[off : off+8]))
			want := int(binary.BigEndian.Uint32(body[off+8 : off+12]))
			f := handles[string(hB)].(*os.File)
			buf := make([]byte, want)
			n, err := f.ReadAt(buf, fileOff)
			if n == 0 && errors.Is(err, io.EOF) {
				sendStatus(id, fxEOF, "eof")
				continue
			}
			var b []byte
			b = append(b, fxpData)
			b = binary.BigEndian.AppendUint32(b, id)
			b = appendBytes(b, buf[:n])
			sendPkt(b)
		case fxpOpendir:
			pB, _, _ := readBytes(body, 0)
			h := strconv.Itoa(nextH)
			nextH++
			handles[h] = resolve(string(pB))
			var b []byte
			b = append(b, fxpHandle)
			b = binary.BigEndian.AppendUint32(b, id)
			b = appendStr(b, h)
			sendPkt(b)
		case fxpReaddir:
			hB, _, _ := readBytes(body, 0)
			hk := string(hB)
			if dirDone[hk] {
				sendStatus(id, fxEOF, "eof")
				continue
			}
			dirDone[hk] = true
			ents, err := os.ReadDir(handles[hk].(string))
			if err != nil {
				sendStatus(id, fxFailure, err.Error())
				continue
			}
			var b []byte
			b = append(b, fxpName)
			b = binary.BigEndian.AppendUint32(b, id)
			b = binary.BigEndian.AppendUint32(b, uint32(len(ents)))
			for _, e := range ents {
				info, _ := e.Info()
				mode := uint32(0o100644)
				if e.IsDir() {
					mode = 0o040755
				}
				b = appendStr(b, e.Name())
				b = appendStr(b, e.Name())
				b = binary.BigEndian.AppendUint32(b, attrSize|attrPermissions)
				b = binary.BigEndian.AppendUint64(b, uint64(info.Size()))
				b = binary.BigEndian.AppendUint32(b, mode)
			}
			sendPkt(b)
		case fxpClose:
			hB, _, _ := readBytes(body, 0)
			if f, ok := handles[string(hB)].(*os.File); ok {
				_ = f.Close()
			}
			delete(handles, string(hB))
			sendStatus(id, fxOK, "ok")
		case fxpRename:
			oldB, off, _ := readBytes(body, 0)
			newB, _, _ := readBytes(body, off)
			if err := os.Rename(resolve(string(oldB)), resolve(string(newB))); err != nil {
				sendStatus(id, fxFailure, err.Error())
			} else {
				sendStatus(id, fxOK, "ok")
			}
		case fxpRemove:
			pB, _, _ := readBytes(body, 0)
			if err := os.Remove(resolve(string(pB))); err != nil {
				sendStatus(id, fxFailure, err.Error())
			} else {
				sendStatus(id, fxOK, "ok")
			}
		case fxpRmdir:
			pB, _, _ := readBytes(body, 0)
			target := resolve(string(pB))
			ents, _ := os.ReadDir(target)
			if len(ents) > 0 {
				sendStatus(id, fxFailure, "directory not empty")
				continue
			}
			if err := os.Remove(target); err != nil {
				sendStatus(id, fxFailure, err.Error())
			} else {
				sendStatus(id, fxOK, "ok")
			}
		}
	}
}
