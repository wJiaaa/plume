// ssh_security_regression_test.go 覆盖全局审阅 L2-13/L2-15/L2-17/L2-14/L2-16 域层先红后绿回归测试。
package sshops

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"plume/internal/core/agent"
)

func TestIPv6EndpointFormattingAndVerification(t *testing.T) {
	if got := JoinEndpoint("::1", 22); got != "[::1]:22" {
		t.Fatalf("JoinEndpoint IPv6 期望 [::1]:22，got=%q", got)
	}
	if got := JoinEndpoint("[::1]", 2222); got != "[::1]:2222" {
		t.Fatalf("带括号 IPv6 不应双重包裹，got=%q", got)
	}
	if duplicateKey("ops", "::1", 22) != duplicateKey("ops", "[::1]", 22) {
		t.Fatal("IPv6 重复主机键应归一化等价")
	}

	// 尝试在真实 IPv6 环回 [::1]:0 上验证端到端建连、ssh_run 审批二次核验与批量快照核验。
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("当前环境未启用 IPv6 环回: %v", err)
	}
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
		ln:       ln,
		addr:     ln.Addr().String(),
		resized:  make(chan [2]int, 4),
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == "v6pass" {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
	}
	cfg.AddHostKey(signer)
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go srv.handleConn(c, cfg)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })

	_, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := st.Upsert(HostInput{Name: "ipv6-node", Address: "::1", Port: port, User: "ops", Password: "v6pass"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TrustHostKeyIfAbsent(pub.Endpoint(), "ssh-ed25519", srv.fp); err != nil {
		t.Fatal(err)
	}

	pool := NewPool(st)
	defer pool.CloseAll()
	ctx := context.Background()
	ls, err := pool.Connect(ctx, pub.ID, ConnectOptions{SkipPTY: true})
	if err != nil {
		t.Fatalf("IPv6 建连失败: %v", err)
	}

	// verifyApprovedTarget 在旧代码因 fmt.Sprintf("::1:%d") 与 "[::1]:%d" 失配 100% 失败，现必须通过。
	if err := verifyApprovedTarget(st, pool, ls.Snapshot()); err != nil {
		t.Fatalf("IPv6 verifyApprovedTarget 失败: %v", err)
	}
	snap, err := PrepareBatchSnapshot(st, pool, []string{pub.ID}, "hostname")
	if err != nil {
		t.Fatalf("IPv6 PrepareBatchSnapshot 失败: %v", err)
	}
	if snap.Targets[0].Addr != pub.Endpoint() {
		t.Fatalf("IPv6 批量快照地址应规范化，want=%q got=%q", pub.Endpoint(), snap.Targets[0].Addr)
	}
	res := ExecuteBatch(ctx, st, pool, snap, 5*time.Second)
	if len(res) != 1 || res[0].Status != "ok" {
		t.Fatalf("IPv6 批量执行应成功，got=%+v", res)
	}
}

func TestBatchEphemeralConnectionIsolatedFromGlobalPool(t *testing.T) {
	srv := startTestSSHServer(t, "pw")
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)

	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := st.Upsert(HostInput{Name: "batch-ephem", Address: host, Port: port, User: "ops", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TrustHostKeyIfAbsent(srv.addr, "ssh-ed25519", srv.fp); err != nil {
		t.Fatal(err)
	}
	pool := NewPool(st)
	defer pool.CloseAll()

	var observedPoolCount atomic.Int32
	var observedByHost atomic.Bool
	srv.execFn = func(cmd string) (string, int, time.Duration) {
		observedPoolCount.Store(int32(len(pool.ListSnapshots())))
		if _, found := pool.FindByHostID(pub.ID); found {
			observedByHost.Store(true)
		}
		return "ephem-ok:" + cmd, 0, 0
	}

	snap, err := PrepareBatchSnapshot(st, pool, []string{pub.ID}, "uname -a")
	if err != nil {
		t.Fatal(err)
	}
	res := ExecuteBatch(context.Background(), st, pool, snap, 5*time.Second)
	if len(res) != 1 || res[0].Status != "ok" {
		t.Fatalf("无活跃会话批量临时执行应成功，got=%+v", res)
	}
	if observedPoolCount.Load() != 0 || observedByHost.Load() {
		t.Fatalf("批量临时非 PTY 连接绝不得注册进全局 pool.sessions：count=%d foundByHost=%v",
			observedPoolCount.Load(), observedByHost.Load())
	}
}

func TestTrustHostKeyIfAbsentAndKeyboardInteractiveHardening(t *testing.T) {
	// 1. TrustHostKeyIfAbsent 拒绝覆盖不同指纹。
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TrustHostKeyIfAbsent("10.0.0.1:22", "ssh-ed25519", "SHA256:first"); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if err := st.TrustHostKeyIfAbsent("10.0.0.1:22", "ssh-ed25519", "SHA256:first"); err != nil {
		t.Fatalf("同指纹幂等写入应成功: %v", err)
	}
	var mis *HostKeyMismatchError
	if err := st.TrustHostKeyIfAbsent("10.0.0.1:22", "ssh-ed25519", "SHA256:attacker"); !errors.As(err, &mis) {
		t.Fatalf("已有不同指纹时 TrustHostKeyIfAbsent 必须返回 HostKeyMismatchError，got=%v", err)
	}
	if kh, _ := st.KnownHost("10.0.0.1:22"); kh.Fingerprint != "SHA256:first" {
		t.Fatalf("原指纹被篡改: %+v", kh)
	}

	// 2. KeyboardInteractive 仅允许单轮且唯一非回显提问发送密码。
	cases := []struct {
		name        string
		challenge   func(client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error)
		wantSuccess bool
		wantLeak    bool
	}{
		{
			name: "single_hidden_prompt_ok",
			challenge: func(client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				ans, err := client("ops", "", []string{"Password:"}, []bool{false})
				if err != nil || len(ans) != 1 || ans[0] != "kbd-secret" {
					return nil, errors.New("auth failed")
				}
				return &ssh.Permissions{}, nil
			},
			wantSuccess: true,
		},
		{
			name: "echo_prompt_rejected",
			challenge: func(client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				ans, err := client("ops", "", []string{"Username/Token:"}, []bool{true})
				if err == nil && len(ans) > 0 && ans[0] == "kbd-secret" {
					return nil, errors.New("LEAKED")
				}
				return nil, errors.New("rejected")
			},
			wantSuccess: false,
		},
		{
			name: "multi_question_rejected",
			challenge: func(client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				ans, err := client("ops", "", []string{"Password:", "OTP:"}, []bool{false, false})
				if err == nil && len(ans) > 0 {
					return nil, errors.New("LEAKED")
				}
				return nil, errors.New("rejected")
			},
			wantSuccess: false,
		},
		{
			name: "second_round_rejected",
			challenge: func(client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				if _, err := client("ops", "", []string{"Password:"}, []bool{false}); err != nil {
					return nil, err
				}
				ans2, err := client("ops", "", []string{"Second secret:"}, []bool{false})
				if err == nil && len(ans2) > 0 && ans2[0] == "kbd-secret" {
					return nil, errors.New("LEAKED")
				}
				return nil, errors.New("second round rejected")
			},
			wantSuccess: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var leaked atomic.Bool
			_, priv, _ := ed25519.GenerateKey(rand.Reader)
			signer, _ := ssh.NewSignerFromKey(priv)
			fp := ssh.FingerprintSHA256(signer.PublicKey())
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			go func() {
				for {
					raw, aerr := ln.Accept()
					if aerr != nil {
						return
					}
					go func(c net.Conn) {
						defer c.Close()
						scfg := &ssh.ServerConfig{
							KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
								perms, cerr := tc.challenge(client)
								if cerr != nil && cerr.Error() == "LEAKED" {
									leaked.Store(true)
								}
								return perms, cerr
							},
						}
						scfg.AddHostKey(signer)
						sc, chans, reqs, serr := ssh.NewServerConn(c, scfg)
						if serr != nil {
							return
						}
						defer sc.Close()
						go ssh.DiscardRequests(reqs)
						for nc := range chans {
							_ = nc.Reject(ssh.Prohibited, "done")
						}
					}(raw)
				}
			}()

			h, ps, _ := net.SplitHostPort(ln.Addr().String())
			port, _ := strconv.Atoi(ps)
			s, _ := OpenStore(t.TempDir())
			pub, _ := s.Upsert(HostInput{Name: tc.name, Address: h, Port: port, User: "ops", Password: "kbd-secret"})
			_ = s.TrustHostKeyIfAbsent(pub.Endpoint(), "ssh-ed25519", fp)
			pool := NewPool(s)
			defer pool.CloseAll()

			_, cerr := pool.Connect(context.Background(), pub.ID, ConnectOptions{SkipPTY: true, DialTimeout: 3 * time.Second})
			if leaked.Load() {
				t.Fatalf("%s: KeyboardInteractive 向非法挑战泄露了密码", tc.name)
			}
			if tc.wantSuccess && cerr != nil {
				t.Fatalf("%s: 合法单轮非回显挑战应成功，got=%v", tc.name, cerr)
			}
			if !tc.wantSuccess && cerr == nil {
				t.Fatalf("%s: 非法挑战必须被拒绝", tc.name)
			}
		})
	}
}

func TestSFTPTraversalConcurrentDownloadFIFORejectAndReqIDMismatch(t *testing.T) {
	// 1. UniqueLocalPath 与 parseNamePacket 严拒 . / .. / \ 及控制字符，同时放行合法双点文件名（R2-L2-08）。
	tmpDir := t.TempDir()
	for _, bad := range []string{"", ".", "..", "../evil.txt", "a/b", `a\b`, "bad\x00name", "bad\nname", "bad\rname"} {
		if _, err := UniqueLocalPath(tmpDir, bad); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("UniqueLocalPath(%q) 应返回 ErrUnsafePath，got=%v", bad, err)
		}
	}
	for _, good := range []string{"v1..2.tar.gz", "a..b.txt", "release..2026"} {
		if !IsSafeEntryName(good) {
			t.Fatalf("IsSafeEntryName(%q) 不应误杀合法双点文件名", good)
		}
		if _, err := UniqueLocalPath(tmpDir, good); err != nil {
			t.Fatalf("UniqueLocalPath(%q) 不应误杀合法双点文件名，got=%v", good, err)
		}
	}

	buildNameResp := func(names ...string) []byte {
		var b []byte
		b = binary.BigEndian.AppendUint32(b, uint32(len(names)))
		for _, n := range names {
			b = appendStr(b, n)
			b = appendStr(b, n)
			b = binary.BigEndian.AppendUint32(b, 0)
		}
		return b
	}
	// 正常 . 与 .. 应安全跳过而不报错，其余合法文件（含双点文件名）正常解析。
	okEnts, err := parseNamePacket(buildNameResp(".", "..", "ok.txt", "v1..2.tar.gz", "a..b.txt"), "/home/ops")
	if err != nil || len(okEnts) != 3 || okEnts[0].Name != "ok.txt" || okEnts[1].Name != "v1..2.tar.gz" || okEnts[2].Name != "a..b.txt" {
		t.Fatalf("parseNamePacket 合法条目解析异常: ents=%+v err=%v", okEnts, err)
	}
	for _, evil := range []string{"../escape", `..\escape`, "sub/file", "bad\x1bname"} {
		if _, err := parseNamePacket(buildNameResp(evil), "/home/ops"); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("parseNamePacket(%q) 应返回 ErrUnsafePath，got=%v", evil, err)
		}
	}
	// [R2-L2-05] 8 字节恶意 count=0x7fffffff / 0xffffffff 必须立刻返回 io.ErrUnexpectedEOF，严禁按 count 预分配导致 OOM。
	for _, hugeCount := range []uint32{0x7fffffff, 0xffffffff, 1000} {
		var evilPkt [8]byte
		binary.BigEndian.PutUint32(evilPkt[:4], hugeCount)
		if _, err := parseNamePacket(evilPkt[:], "/home/ops"); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("parseNamePacket(count=0x%x) 必须返回 io.ErrUnexpectedEOF 防 OOM，got=%v", hugeCount, err)
		}
	}

	// 2. 并发 DownloadFile（O_EXCL 遇 ErrExist 循环递增序号重试）+ FIFO 拒绝不挂死。
	srv := startTestSSHServer(t, "pw")
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	st, _ := OpenStore(t.TempDir())
	pub, _ := st.Upsert(HostInput{Name: "sftp-srv", Address: host, Port: port, User: "ops", Password: "pw"})
	_ = st.TrustHostKeyIfAbsent(srv.addr, "ssh-ed25519", srv.fp)
	pool := NewPool(st)
	defer pool.CloseAll()

	ctx := context.Background()
	ls, err := pool.Connect(ctx, pub.ID, ConnectOptions{SkipPTY: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(srv.sftpRoot, "report.log"), []byte("payload-123"), 0o600)

	const workers = 8
	dlDir := t.TempDir()
	var wg sync.WaitGroup
	saved := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cli, cerr := ls.OpenSFTP(ctx)
			if cerr != nil {
				errs[idx] = cerr
				return
			}
			defer cli.Close()
			saved[idx], errs[idx] = cli.DownloadFile(ctx, "/report.log", dlDir, nil)
		}(i)
	}
	wg.Wait()
	seenPaths := map[string]bool{}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("并发下载 #%d 失败（O_EXCL 未重试）: %v", i, errs[i])
		}
		if seenPaths[saved[i]] {
			t.Fatalf("并发下载产出重复路径: %s", saved[i])
		}
		seenPaths[saved[i]] = true
	}

	// FIFO 文件上传必须立刻拒绝（绝不在 os.Open 上阻塞挂死）。
	if runtime.GOOS != "windows" {
		fifoPath := filepath.Join(t.TempDir(), "named.pipe")
		if merr := mkfifoForTest(fifoPath, 0o600); merr == nil {
			cli, cerr := ls.OpenSFTP(ctx)
			if cerr != nil {
				t.Fatal(cerr)
			}
			defer cli.Close()
			upCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if _, uerr := cli.UploadFile(upCtx, fifoPath, "/", nil); !errors.Is(uerr, ErrNonRegularUploadBlocked) {
				t.Fatalf("上传 FIFO 必须立即返回 ErrNonRegularUploadBlocked，got=%v", uerr)
			}
		}
	}

	// 3. roundTrip 强校验响应包 reqID 匹配。
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go func() {
		defer s2cW.Close()
		defer c2sR.Close()
		readPkt := func() ([]byte, error) {
			var hdr [4]byte
			if _, err := io.ReadFull(c2sR, hdr[:]); err != nil {
				return nil, err
			}
			buf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
			_, err := io.ReadFull(c2sR, buf)
			return buf, err
		}
		writePkt := func(pkt []byte) {
			var hdr [4]byte
			binary.BigEndian.PutUint32(hdr[:], uint32(len(pkt)))
			_, _ = s2cW.Write(hdr[:])
			_, _ = s2cW.Write(pkt)
		}
		// 1) FXP_INIT -> FXP_VERSION
		if _, err := readPkt(); err != nil {
			return
		}
		var ver [5]byte
		ver[0] = fxpVersion
		binary.BigEndian.PutUint32(ver[1:5], 3)
		writePkt(ver[:])

		// 2) 下一条请求故意返回错误的 reqID = got + 99
		pkt, err := readPkt()
		if err != nil || len(pkt) < 5 {
			return
		}
		reqID := binary.BigEndian.Uint32(pkt[1:5])
		var badResp []byte
		badResp = append(badResp, fxpStatus)
		badResp = binary.BigEndian.AppendUint32(badResp, reqID+99)
		badResp = binary.BigEndian.AppendUint32(badResp, fxOK)
		badResp = appendStr(badResp, "ok")
		badResp = appendStr(badResp, "en")
		writePkt(badResp)
	}()

	sftpCli, err := NewSFTPFromPipes(ctx, s2cR, c2sW, func() error {
		_ = c2sW.Close()
		_ = s2cR.Close()
		return nil
	})
	if err != nil {
		t.Fatalf("SFTP 握手失败: %v", err)
	}
	if _, err := sftpCli.HomeDir(ctx); !errors.Is(err, ErrSFTPReqIDMismatch) {
		t.Fatalf("响应 reqID 不匹配必须返回 ErrSFTPReqIDMismatch，got=%v", err)
	}
}

func TestMetricsProbeForgetAndApprovalDenyForTargetSession(t *testing.T) {
	// 1. MetricsPoller 实时探针 + ForgetSession 清理 prev 缓存。
	var calls atomic.Int32
	var focused atomic.Bool
	focused.Store(true)
	poller := NewMetricsPoller(time.Second, nil)
	poller.SetTarget(probeMetricsExec{id: "sid-1", calls: &calls})
	poller.SetActive(true)
	poller.SetActiveProbe(func() bool { return focused.Load() })

	if !poller.PollOnce(context.Background()) || calls.Load() != 1 {
		t.Fatalf("聚焦且探针为真时应采样 1 次，got=%d", calls.Load())
	}
	focused.Store(false)
	if poller.IsActive() || poller.PollOnce(context.Background()) || calls.Load() != 1 {
		t.Fatalf("实时探针返回 false 时必须零发包，got calls=%d", calls.Load())
	}
	poller.ForgetSession("sid-1")
	poller.mu.Lock()
	_, hasPrev := poller.prev["sid-1"]
	curTarget := poller.target
	poller.mu.Unlock()
	if hasPrev || curTarget != nil {
		t.Fatalf("ForgetSession 必须清空 prev[sid] 与匹配的 target: hasPrev=%v target=%v", hasPrev, curTarget)
	}

	// 2. ApprovalGate.DenyForTargetSession 仅拒绝指定目标会话的挂起审批单。
	gate := NewApprovalGate(nil)
	ch1 := make(chan ApprovalDecision, 1)
	ch2 := make(chan ApprovalDecision, 1)
	go func() {
		d, _ := gate.Request(context.Background(), ApprovalRequest{ID: "a1", TargetSessionID: "ssh-A", Command: "ls"})
		ch1 <- d
	}()
	go func() {
		d, _ := gate.Request(context.Background(), ApprovalRequest{ID: "a2", TargetSessionID: "ssh-B", Command: "pwd"})
		ch2 <- d
	}()

	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for gate.PendingCount() < 2 {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待 2 条审批入队超时，got=%d", gate.PendingCount())
		}
	}
	if n := gate.DenyForTargetSession("ssh-A", "tab closed"); n != 1 {
		t.Fatalf("DenyForTargetSession 期望拒绝 1 条，got=%d", n)
	}
	select {
	case d := <-ch1:
		if d.Approved || !strings.Contains(d.RejectReason, "tab closed") {
			t.Fatalf("ssh-A 审批单应被拒绝，got=%+v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 ssh-A 拒绝回执超时")
	}
	if gate.PendingCount() != 1 {
		t.Fatalf("ssh-B 审批单不应受影响，got pending=%d", gate.PendingCount())
	}
	gate.Resolve("a2", ApprovalDecision{Approved: true})
	select {
	case d := <-ch2:
		if !d.Approved {
			t.Fatalf("ssh-B 应仍可正常批准，got=%+v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 ssh-B 批准回执超时")
	}
}

var _ agent.Tool = (*sshRunTool)(nil)
