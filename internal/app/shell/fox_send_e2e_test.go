//go:build e2e

// fox_send_e2e_test.go 启动真实本分支 Plume 二进制配合本地 OpenAI SSE 回放服务，
// 在隔离数据目录内零抢焦点核对八类发送反应从下落演到钻走，并导出关键帧与外观设置深浅截图。
package shell

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

type autoBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type autoNode struct {
	ID     any        `json:"id"`
	Key    string     `json:"key"`
	Role   string     `json:"role"`
	Label  string     `json:"label"`
	Value  string     `json:"value"`
	Bounds autoBounds `json:"bounds"`
}

type autoRPC struct {
	sockPath string
	nextID   int
}

func (a *autoRPC) call(method string, params map[string]any) (json.RawMessage, error) {
	conn, err := net.DialTimeout("unix", a.sockPath, 1500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	a.nextID++
	req := map[string]any{"id": a.nextID, "method": method}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("%s: %s", method, resp.Error.Message)
	}
	return resp.Result, nil
}

func (a *autoRPC) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := a.call("windows", nil)
		if err == nil {
			var res struct {
				Windows []json.RawMessage `json:"windows"`
			}
			if json.Unmarshal(raw, &res) == nil && len(res.Windows) > 0 {
				return nil
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	return fmt.Errorf("automation socket %s not ready", a.sockPath)
}

func (a *autoRPC) nodes() ([]autoNode, error) {
	raw, err := a.call("tree", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Nodes []autoNode `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Nodes, nil
}

func (a *autoRPC) findAll(pred func(autoNode) bool) ([]autoNode, error) {
	all, err := a.nodes()
	if err != nil {
		return nil, err
	}
	var out []autoNode
	for _, n := range all {
		if pred(n) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (a *autoRPC) findFirst(role, label string) (*autoNode, error) {
	nodes, err := a.findAll(func(n autoNode) bool {
		if role != "" && n.Role != role {
			return false
		}
		if label != "" && n.Label != label {
			return false
		}
		return n.Bounds.Width > 0 && n.Bounds.Height > 0
	})
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	n := nodes[0]
	return &n, nil
}

func (a *autoRPC) waitNode(role, label string, timeout time.Duration) (*autoNode, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		n, err := a.findFirst(role, label)
		if err == nil && n != nil {
			return n, nil
		}
		time.Sleep(40 * time.Millisecond)
	}
	return nil, fmt.Errorf("未找到节点 role=%q label=%q", role, label)
}

func (a *autoRPC) input(events []map[string]any) error {
	_, err := a.call("input", map[string]any{"events": events})
	return err
}

func (a *autoRPC) click(x, y float64) error {
	return a.input([]map[string]any{
		{"type": "pointerMove", "x": x, "y": y},
		{"type": "click", "x": x, "y": y, "button": "left"},
	})
}

func (a *autoRPC) clickNode(n *autoNode) error {
	return a.click(n.Bounds.X+n.Bounds.Width/2, n.Bounds.Y+n.Bounds.Height/2)
}

func (a *autoRPC) key(keySpec string) error {
	return a.input([]map[string]any{{"type": "key", "key": keySpec}})
}

func (a *autoRPC) typeText(text string) error {
	return a.input([]map[string]any{{"type": "text", "text": text}})
}

func (a *autoRPC) wheel(x, y, dy float64) error {
	return a.input([]map[string]any{
		{"type": "pointerMove", "x": x, "y": y},
		{"type": "wheel", "x": x, "y": y, "dx": 0, "dy": dy, "precise": true},
	})
}

func (a *autoRPC) idle(ms int) {
	_, _ = a.call("idle", map[string]any{"timeout": ms})
}

func (a *autoRPC) captureRGBA() (*image.RGBA, error) {
	raw, err := a.call("capture", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		PNG string `json:"png"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	buf, err := base64.StdEncoding.DecodeString(res.PNG)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba, nil
}

type foxTraceEntry struct {
	TSMS    int64   `json:"ts_ms"`
	Clock   float64 `json:"clock"`
	GazeX   int     `json:"gazeX"`
	GazeY   int     `json:"gazeY"`
	HeadX   int     `json:"headX"`
	HeadY   int     `json:"headY"`
	FY      int     `json:"fy"`
	EarL    string  `json:"earL"`
	Eyes    string  `json:"eyes"`
	Mouth   int     `json:"mouth"`
	Prop    string  `json:"prop"`
	Body    string  `json:"body"`
	Reduced bool    `json:"reduced"`
	Act     string  `json:"act"`
	ActT    float64 `json:"actT"`
	FoxX    float64 `json:"foxX"`
	FoxY    float64 `json:"foxY"`
	FoxH    float64 `json:"foxH"`
	Alpha   float64 `json:"alpha"`
}

func readFoxTraceFrom(path string, offset int64) ([]foxTraceEntry, int64) {
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) <= offset {
		return nil, offset
	}
	chunk := data[offset:]
	var out []foxTraceEntry
	for _, line := range strings.Split(string(chunk), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e foxTraceEntry
		if json.Unmarshal([]byte(line), &e) == nil {
			out = append(out, e)
		}
	}
	return out, int64(len(data))
}

func writeDemoAttachmentPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 96; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(40 + x*2),
				G: uint8(90 + y),
				B: uint8(220 - x),
				A: 255,
			})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func savePNGFile(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func drawLabelBar(dst *image.RGBA, x, y, w, h int, text string) {
	draw.Draw(dst, image.Rect(x, y, x+w, y+h), &image.Uniform{C: color.RGBA{26, 28, 34, 255}}, image.Point{}, draw.Src)
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(color.RGBA{242, 244, 248, 255}),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x+10, y+h-8),
	}
	d.DrawString(text)
}

func cropAndScale2x(src *image.RGBA, crop image.Rectangle) *image.RGBA {
	sb := src.Bounds()
	crop = crop.Intersect(sb)
	if crop.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	dst := image.NewRGBA(image.Rect(0, 0, crop.Dx()*2, crop.Dy()*2))
	for y := 0; y < crop.Dy(); y++ {
		for x := 0; x < crop.Dx(); x++ {
			c := src.RGBAAt(crop.Min.X+x, crop.Min.Y+y)
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					dst.SetRGBA(x*2+dx, y*2+dy, c)
				}
			}
		}
	}
	return dst
}

func findOrangeBox(img *image.RGBA, region image.Rectangle) (image.Rectangle, int) {
	if img == nil {
		return image.Rectangle{}, 0
	}
	b := img.Bounds()
	if !region.Empty() {
		b = b.Intersect(region)
	}
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.A > 200 && int(c.R) >= 205 && int(c.G) >= 85 && int(c.G) <= 170 && int(c.B) <= 98 {
				count++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if count == 0 {
		return image.Rectangle{}, 0
	}
	return image.Rect(minX, minY, maxX, maxY), count
}

func countRGBADiff(a, b *image.RGBA, region image.Rectangle) int {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return -1
	}
	r := a.Bounds()
	if !region.Empty() {
		r = r.Intersect(region)
	}
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca := a.RGBAAt(x, y)
			cb := b.RGBAAt(x, y)
			if ca != cb {
				n++
			}
		}
	}
	return n
}

func TestHomeFoxRealPlumeSendReactionsAndSettingsAcceptance(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("真实 Plume 二进制桌面验收仅在 macOS 运行")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	shotsDir := filepath.Join(repoRoot, "notes", "agy", "shots", "px-5")
	sendShotsDir := filepath.Join(repoRoot, "notes", "agy", "shots", "px-7-cut2")
	binPath := stagePlumeE2EBinary(t, repoRoot)

	// 1. 启动本地 OpenAI SSE 回放服务，不碰真实账号与外部网络。
	var httpReqs atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpReqs.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"id":"chatcmpl-local","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"已收到。"},"finish_reason":null}]}`,
			`{"id":"chatcmpl-local","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		}
		for _, ch := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", ch)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(srv.Close)

	// 2. 准备隔离临时数据目录、本地回放模型配置与测试图片附件。
	dataDir := t.TempDir()
	pref := prefs.DefaultPreferences()
	pref.Theme = "light"
	pref.OnboardingCompleted = true
	pref.FoxIntroCompleted = true
	pref.Model = "local-replay/local-echo"
	prefRaw, err := json.MarshalIndent(pref, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "preferences.json"), prefRaw, 0o600); err != nil {
		t.Fatalf("写入临时偏好失败: %v", err)
	}
	pStore := providers.NewStore(dataDir)
	if err := pStore.Save([]llm.ProviderConfig{{
		ID:      "local-replay",
		Name:    "Local Replay",
		API:     llm.APIOpenAIChat,
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-local-replay-only",
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID:         "local-echo",
			Name:            "Local Echo",
			ContextWindow:   32768,
			MaxOutputTokens: 4096,
			SupportsImages:  true,
		}},
	}}); err != nil {
		t.Fatalf("写入本地回放模型配置失败: %v", err)
	}
	demoImgPath := filepath.Join(dataDir, "demo-attach.png")
	writeDemoAttachmentPNG(t, demoImgPath)

	sockDir, err := os.MkdirTemp("/tmp", "pfox5-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockSeq := 0

	startApp := func(tracePath string) (*exec.Cmd, *autoRPC, func()) {
		sockSeq++
		sockPath := filepath.Join(sockDir, fmt.Sprintf("a%d.sock", sockSeq))
		logPath := filepath.Join(dataDir, fmt.Sprintf("plume-%d.log", sockSeq))
		lf, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binPath)
		cmd.Stdout = lf
		cmd.Stderr = lf
		// 隐藏窗口没有逐帧回调、演不了动画，所以开真实可见窗口，靠静默模式不进程序坞、不抢焦点。
		cmd.Env = append(os.Environ(),
			"PLUME_MYGO_HOME="+dataDir,
			"PLUME_FOX_INTRO_QUIET=1",
			"MYGO_AUTOMATION="+sockPath,
			"PLUME_FOX_E2E_TRACE="+tracePath,
			"PLUME_E2E_ATTACH_FILE="+demoImgPath,
		)
		if err := cmd.Start(); err != nil {
			_ = lf.Close()
			t.Fatalf("启动真实 Plume 失败: %v", err)
		}
		_ = lf.Close()
		rpc := &autoRPC{sockPath: sockPath}
		stop := func() {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(os.Interrupt)
				done := make(chan struct{})
				go func() {
					_, _ = cmd.Process.Wait()
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-done
				}
			}
		}
		t.Cleanup(stop)
		if err := rpc.waitReady(15 * time.Second); err != nil {
			logBytes, _ := os.ReadFile(logPath)
			t.Fatalf("Plume 自动化端口未就绪: %v\nlog:\n%s", err, string(logBytes))
		}
		rpc.idle(1500)
		return cmd, rpc, stop
	}

	m := locales.In("zh-Hans")
	foxSwitchName := m.SettingsHomePixelFoxTitle()
	appearanceNavName := m.SettingsNavAppearance()
	sendBtnName := m.CommonSend()
	attachBtnName := m.AppAttachDialogTitle()

	scrollSettingsNodeIntoView := func(rpc *autoRPC, role, label string) *autoNode {
		t.Helper()
		for attempt := 0; attempt < 30; attempt++ {
			n, err := rpc.findFirst(role, label)
			if err == nil && n != nil {
				if n.Bounds.Y >= 140 && n.Bounds.Y+n.Bounds.Height <= 660 {
					return n
				}
				if n.Bounds.Y > 660 {
					_ = rpc.wheel(760, 420, 360)
				} else {
					_ = rpc.wheel(760, 420, -360)
				}
			} else {
				_ = rpc.wheel(760, 420, 360)
			}
			time.Sleep(80 * time.Millisecond)
		}
		n, err := rpc.waitNode(role, label, 3*time.Second)
		if err != nil {
			t.Fatalf("外观设置页未找到节点 role=%q label=%q: %v", role, label, err)
		}
		if n.Bounds.Y < 80 || n.Bounds.Y > 720 {
			t.Fatalf("外观设置页节点未滚入可视区 role=%q label=%q bounds=%+v", role, label, n.Bounds)
		}
		return n
	}

	scrollSettingsToSwitch := func(rpc *autoRPC) *autoNode {
		return scrollSettingsNodeIntoView(rpc, "switch", foxSwitchName)
	}

	openAppearanceSettings := func(rpc *autoRPC) {
		t.Helper()
		if err := rpc.key("cmd+,"); err != nil {
			t.Fatalf("打开设置失败: %v", err)
		}
		nav, err := rpc.waitNode("", appearanceNavName, 4*time.Second)
		if err != nil {
			t.Fatalf("未找到外观导航项 %q: %v", appearanceNavName, err)
		}
		if err := rpc.clickNode(nav); err != nil {
			t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond)
		rpc.idle(1000)
	}

	// ==================== 阶段 1：外观设置页深/浅截图 + 开关即时生效与重启保持 ====================
	trace1 := filepath.Join(dataDir, "trace-1.jsonl")
	_, rpc1, stop1 := startApp(trace1)

	homeInitialImg, err := rpc1.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	_, initialOrange := findOrangeBox(homeInitialImg, image.Rectangle{})
	if initialOrange < 120 {
		t.Fatalf("默认开启时真实首页应显示小狐狸，orange=%d", initialOrange)
	}

	// 打开外观设置，滚到「首页小狐狸」开关处拍浅色图。
	openAppearanceSettings(rpc1)
	swLight := scrollSettingsToSwitch(rpc1)
	time.Sleep(200 * time.Millisecond)
	lightSettingsImg, err := rpc1.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	savePNGFile(t, filepath.Join(shotsDir, "settings-appearance-light.png"), lightSettingsImg)
	t.Logf("saved settings-appearance-light.png (%dx%d), switch=%v",
		lightSettingsImg.Bounds().Dx(), lightSettingsImg.Bounds().Dy(), swLight.Bounds)

	// 滚回顶部切深色主题，再滚到「首页小狐狸」开关处拍深色图。
	darkBtn := scrollSettingsNodeIntoView(rpc1, "", m.SettingsThemeDark())
	if err := rpc1.clickNode(darkBtn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	rpc1.idle(800)
	swDark := scrollSettingsToSwitch(rpc1)
	time.Sleep(200 * time.Millisecond)
	darkSettingsImg, err := rpc1.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	savePNGFile(t, filepath.Join(shotsDir, "settings-appearance-dark.png"), darkSettingsImg)
	// 校验浅色图背景更亮、深色图背景更暗，防止未切成功。
	lightBg := lightSettingsImg.RGBAAt(lightSettingsImg.Bounds().Dx()/2, lightSettingsImg.Bounds().Dy()/2)
	darkBg := darkSettingsImg.RGBAAt(darkSettingsImg.Bounds().Dx()/2, darkSettingsImg.Bounds().Dy()/2)
	if int(lightBg.R)+int(lightBg.G)+int(lightBg.B) <= int(darkBg.R)+int(darkBg.G)+int(darkBg.B)+180 {
		t.Fatalf("外观设置页深浅主题切换未生效: lightCenter=%v darkCenter=%v", lightBg, darkBg)
	}
	t.Logf("saved settings-appearance-dark.png (%dx%d), switch=%v lightBg=%v darkBg=%v",
		darkSettingsImg.Bounds().Dx(), darkSettingsImg.Bounds().Dy(), swDark.Bounds, lightBg, darkBg)

	// 切回浅色主题后关闭「首页小狐狸」开关，验证立刻消失且重启保持关闭。
	lightBtn := scrollSettingsNodeIntoView(rpc1, "", m.SettingsThemeLight())
	if err := rpc1.clickNode(lightBtn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(350 * time.Millisecond)
	rpc1.idle(800)
	swOff := scrollSettingsToSwitch(rpc1)
	if err := rpc1.clickNode(swOff); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = rpc1.key("escape")
	time.Sleep(300 * time.Millisecond)
	rpc1.idle(1000)

	homeAfterOff, err := rpc1.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	_, offOrange := findOrangeBox(homeAfterOff, image.Rectangle{})
	if offOrange != 0 {
		t.Fatalf("关闭设置开关后真实首页小狐狸未立刻消失: orange=%d", offOrange)
	}
	if !waitCondition(3*time.Second, 30*time.Millisecond, func() bool {
		p, perr := prefs.LoadPreferences(dataDir)
		return perr == nil && !p.HomePixelFoxEnabled()
	}) {
		t.Fatal("关闭首页小狐狸后 preferences.json 未在 3s 内落盘")
	}
	stop1()

	// 重启真实 Plume：仍为关闭状态；再打开开关：立刻回来坐好。
	trace2 := filepath.Join(dataDir, "trace-2.jsonl")
	_, rpc2, stop2 := startApp(trace2)
	homeAfterRestart, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	_, restartOrange := findOrangeBox(homeAfterRestart, image.Rectangle{})
	if restartOrange != 0 {
		t.Fatalf("重启后首页小狐狸应仍为关闭，orange=%d", restartOrange)
	}

	openAppearanceSettings(rpc2)
	swOn := scrollSettingsToSwitch(rpc2)
	if err := rpc2.clickNode(swOn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = rpc2.key("escape")
	time.Sleep(350 * time.Millisecond)
	rpc2.idle(1000)

	homeAfterReopen, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	_, reopenOrange := findOrangeBox(homeAfterReopen, image.Rectangle{})
	if reopenOrange < 120 {
		t.Fatalf("重新打开开关后真实首页小狐狸未回来: orange=%d", reopenOrange)
	}
	t.Logf("toggle acceptance PASS: initial=%d off=%d restart=%d reopen=%d",
		initialOrange, offOrange, restartOrange, reopenOrange)

	// ==================== 阶段 2：真实 Plume 发送八种内容录帧并拼出关键帧总览 ====================
	longText := strings.Repeat("请帮我梳理这份系统设计文档的核心架构、数据流转边界、容错回滚机制与回归验收指标清单。", 20)
	sendCases := []struct {
		id         string
		label      string
		text       string
		attachImg  bool
		wantAction string
	}{
		{"praise", "1. Praise [praise]", "谢谢，太棒了", false, "praise"},
		{"error", "2. Error [error]", "报错了 panic: nil", false, "error"},
		{"question", "3. Question [question]", "这是什么？", false, "question"},
		{"code", "4. Code [code]", "func add(a, b int) int { return a + b }", false, "code"},
		{"long", "5. Long [readScroll]", longText, false, "readScroll"},
		{"attachment", "6. Image [inspect]", "", true, "inspect"},
		{"short", "7. Short [greet]", "嗯", false, "greet"},
		{"other", "8. Other [flip]", "帮我写个脚本", false, "flip"},
	}

	findComposerInput := func(rpc *autoRPC) *autoNode {
		t.Helper()
		nodes, err := rpc.findAll(func(n autoNode) bool {
			return (n.Role == "textField" || n.Role == "textArea" || n.Role == "textbox" || n.Role == "input") && n.Bounds.Width > 200
		})
		if err != nil || len(nodes) == 0 {
			t.Fatalf("找不到首页输入框节点: err=%v count=%d", err, len(nodes))
		}
		n := nodes[0]
		return &n
	}

	type shotTile struct {
		title string
		img   *image.RGBA
		act   string
		eyes  string
		prop  string
	}
	tiles := make([]shotTile, 0, len(sendCases))
	var traceOffset int64

	for _, tc := range sendCases {
		// 回到干净的新首页。
		if err := rpc2.key("cmd+n"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(260 * time.Millisecond)
		rpc2.idle(800)

		reqBefore := httpReqs.Load()
		_, traceOffset = readFoxTraceFrom(trace2, traceOffset)

		if tc.attachImg {
			attBtn, err := rpc2.waitNode("button", attachBtnName, 3*time.Second)
			if err != nil {
				t.Fatalf("%s: 找不到附件按钮 %q: %v", tc.id, attachBtnName, err)
			}
			if err := rpc2.clickNode(attBtn); err != nil {
				t.Fatal(err)
			}
			time.Sleep(450 * time.Millisecond)
			rpc2.idle(800)
		} else {
			inputNode := findComposerInput(rpc2)
			if err := rpc2.clickNode(inputNode); err != nil {
				t.Fatal(err)
			}
			time.Sleep(80 * time.Millisecond)
			if err := rpc2.typeText(tc.text); err != nil {
				t.Fatalf("%s: 输入文本失败: %v", tc.id, err)
			}
			time.Sleep(150 * time.Millisecond)
		}

		sendBtn, err := rpc2.waitNode("button", sendBtnName, 3*time.Second)
		if err != nil {
			t.Fatalf("%s: 找不到发送按钮 %q: %v", tc.id, sendBtnName, err)
		}
		if err := rpc2.clickNode(sendBtn); err != nil {
			t.Fatal(err)
		}

		// 反应演到中段时抓几帧，保留狐狸最完整的那一帧。
		var bestFrame *image.RGBA
		var bestBox image.Rectangle
		bestOrange := 0
		for _, waitMS := range []time.Duration{1100, 250, 250} {
			time.Sleep(waitMS * time.Millisecond)
			fr, cerr := rpc2.captureRGBA()
			if cerr != nil {
				continue
			}
			b, cnt := findOrangeBox(fr, image.Rectangle{})
			if cnt > bestOrange {
				bestOrange = cnt
				bestFrame = fr
				bestBox = b
			}
		}
		if bestFrame == nil || bestOrange < 60 {
			t.Fatalf("%s: 真机发送后未拍到狐狸反应 (orange=%d)", tc.id, bestOrange)
		}
		savePNGFile(t, filepath.Join(sendShotsDir, "real-"+tc.id+".png"), bestFrame)

		// 等整段演出收场：按顺序经过下落、反应、钻走，且反应没有被中途打断。
		wantOrder := []string{"sendRide", tc.wantAction, "sendLeave"}
		var entries []foxTraceEntry
		var order []string
		finished := waitCondition(time.Duration(pixelfox.SendShowMaxSec*float64(time.Second)), 100*time.Millisecond, func() bool {
			entries, _ = readFoxTraceFrom(trace2, traceOffset)
			order = order[:0]
			lastLeaveT := 0.0
			for _, e := range entries {
				if !strings.HasPrefix(e.Act, "send") && e.Act != tc.wantAction && len(order) == 0 {
					continue
				}
				if e.Act != "" && (len(order) == 0 || order[len(order)-1] != e.Act) {
					order = append(order, e.Act)
				}
				if e.Act == "sendLeave" {
					lastLeaveT = e.ActT
				}
			}
			return lastLeaveT > 1.3
		})
		if !finished || !slices.Equal(order, wantOrder) {
			t.Fatalf("%s: 演出顺序 %v，应为 %v (entries=%d httpDelta=%d)", tc.id, order, wantOrder, len(entries), httpReqs.Load()-reqBefore)
		}
		time.Sleep(250 * time.Millisecond)
		_, traceOffset = readFoxTraceFrom(trace2, traceOffset)
		matchedAct := tc.wantAction
		matchedEyes := ""
		matchedProp := ""
		reactSec := 0.0
		maxGapMS, reactFrames := int64(0), 0
		for i, e := range entries {
			if e.Act != tc.wantAction {
				continue
			}
			reactFrames++
			reactSec = max(reactSec, e.ActT)
			if i > 0 && entries[i-1].Act == tc.wantAction {
				maxGapMS = max(maxGapMS, e.TSMS-entries[i-1].TSMS)
			}
			if matchedEyes == "" || e.Eyes != "open" {
				matchedEyes = e.Eyes
			}
			if e.Prop != "" {
				matchedProp = e.Prop
			}
		}
		if reactSec < 1.9 {
			t.Fatalf("%s: 反应只演了 %.2fs", tc.id, reactSec)
		}
		if httpReqs.Load() <= reqBefore {
			t.Fatalf("%s: 本地回放服务未收到真实 HTTP 请求", tc.id)
		}
		afterImg, err := rpc2.captureRGBA()
		if err != nil {
			t.Fatal(err)
		}
		// 仅检查底部输入框上方区域是否残留狐狸。
		checkZone := image.Rect(bestBox.Min.X-40, bestBox.Min.Y-40, bestBox.Max.X+40, bestBox.Max.Y+40)
		_, residual := findOrangeBox(afterImg, checkZone)
		if residual != 0 {
			t.Fatalf("%s: 演完后仍残留狐狸像素 residual=%d", tc.id, residual)
		}

		// 以狐狸包围盒为中心裁切 280x190 真实像素窗口并 2x 放大，完整保留头顶小道具、右侧彩虹与输入框上沿。
		cx := (bestBox.Min.X + bestBox.Max.X) / 2
		cy := (bestBox.Min.Y + bestBox.Max.Y) / 2
		crop := image.Rect(cx-125, cy-128, cx+155, cy+62)
		if crop.Min.X < 0 {
			crop = crop.Add(image.Pt(-crop.Min.X, 0))
		}
		if crop.Min.Y < 0 {
			crop = crop.Add(image.Pt(0, -crop.Min.Y))
		}
		if crop.Max.X > bestFrame.Bounds().Max.X {
			crop = crop.Add(image.Pt(bestFrame.Bounds().Max.X-crop.Max.X, 0))
		}
		if crop.Max.Y > bestFrame.Bounds().Max.Y {
			crop = crop.Add(image.Pt(0, bestFrame.Bounds().Max.Y-crop.Max.Y))
		}
		title := fmt.Sprintf("%s | act=%s eyes=%s prop=%s", tc.label, matchedAct, matchedEyes, matchedProp)
		tiles = append(tiles, shotTile{
			title: title,
			img:   cropAndScale2x(bestFrame, crop),
			act:   matchedAct,
			eyes:  matchedEyes,
			prop:  matchedProp,
		})
		t.Logf("send case %-10s PASS: order=%v react=%.2fs frames=%d maxGap=%dms eyes=%s prop=%s orange=%d httpReqs=%d",
			tc.id, order, reactSec, reactFrames, maxGapMS, matchedEyes, matchedProp, bestOrange, httpReqs.Load()-reqBefore)
	}

	// 拼接 2×4 八类反应关键帧总览图。
	const (
		cols  = 4
		rows  = 2
		pad   = 14
		barH  = 24
		cellW = 560
		cellH = 380
	)
	gridW := pad + cols*(cellW+pad)
	gridH := pad + rows*(cellH+barH+pad)
	sheet := image.NewRGBA(image.Rect(0, 0, gridW, gridH))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{18, 20, 24, 255}}, image.Point{}, draw.Src)
	for i, tile := range tiles {
		col := i % cols
		row := i / cols
		x0 := pad + col*(cellW+pad)
		y0 := pad + row*(cellH+barH+pad)
		drawLabelBar(sheet, x0, y0, cellW, barH, tile.title)
		draw.Draw(sheet, image.Rect(x0, y0+barH, x0+tile.img.Bounds().Dx(), y0+barH+tile.img.Bounds().Dy()), tile.img, image.Point{}, draw.Src)
	}
	savePNGFile(t, filepath.Join(sendShotsDir, "real-reactions-8.png"), sheet)
	t.Logf("saved real-reactions-8.png (%dx%d)", sheet.Bounds().Dx(), sheet.Bounds().Dy())

	// ==================== 阶段 3：开启减弱动态效果再发一次 ====================
	openAppearanceSettings(rpc2)
	// 滚到「动效」入口并点进动效设置页，切换「减少动态效果」为开启。
	_ = scrollSettingsToSwitch(rpc2)
	motionEntryBtn, err := rpc2.waitNode("button", m.SettingsAppearanceMotionEntryAction(), 3*time.Second)
	if err != nil {
		t.Fatalf("未找到外观页动效入口按钮 %q: %v", m.SettingsAppearanceMotionEntryAction(), err)
	}
	if err := rpc2.clickNode(motionEntryBtn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	onBtn := scrollSettingsNodeIntoView(rpc2, "", m.SettingsReduceMotionOn())
	if err := rpc2.clickNode(onBtn); err != nil {
		t.Fatal(err)
	}
	if !waitCondition(3*time.Second, 30*time.Millisecond, func() bool {
		p, perr := prefs.LoadPreferences(dataDir)
		return perr == nil && p.ReduceMotionMode() == "on"
	}) {
		t.Fatal("动效设置页点击开启减少动态效果后 preferences.json 未落盘 reduceMotion=on")
	}
	time.Sleep(200 * time.Millisecond)
	_ = rpc2.key("escape")
	time.Sleep(250 * time.Millisecond)
	_ = rpc2.key("cmd+n")
	time.Sleep(300 * time.Millisecond)
	rpc2.idle(800)

	// 静置 1.0 秒验证无连续帧波动。
	idleA, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	foxBoxIdle, idleOrange := findOrangeBox(idleA, image.Rectangle{})
	if idleOrange < 120 {
		t.Fatalf("减弱动态效果下首页应静坐可见，orange=%d", idleOrange)
	}
	time.Sleep(1000 * time.Millisecond)
	idleB, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	foxRegion := image.Rect(foxBoxIdle.Min.X-60, foxBoxIdle.Min.Y-60, foxBoxIdle.Max.X+60, foxBoxIdle.Max.Y+60)
	if d := countRGBADiff(idleA, idleB, foxRegion); d != 0 {
		t.Fatalf("减弱动态效果下静置 1s 狐狸区域仍有像素波动: diff=%d", d)
	}

	// 再发一条消息，确认仅静态换表情（reduced=true, foxH=0），约 1.6 秒后直接消失。
	_, traceOffset = readFoxTraceFrom(trace2, traceOffset)
	inputNode := findComposerInput(rpc2)
	if err := rpc2.clickNode(inputNode); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := rpc2.typeText("谢谢，太棒了"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	sendBtn, err := rpc2.waitNode("button", sendBtnName, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := rpc2.clickNode(sendBtn); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	during, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	foxBoxDuring, duringOrange := findOrangeBox(during, image.Rectangle{})
	time.Sleep(1400 * time.Millisecond)
	after, err := rpc2.captureRGBA()
	if err != nil {
		t.Fatal(err)
	}
	_, afterOrange := findOrangeBox(after, foxBoxDuring.Inset(-40))
	if duringOrange < 120 || afterOrange != 0 {
		t.Fatalf("减弱动态效果发送应先静态出现、再直接消失: 期间 orange=%d 之后 orange=%d", duringOrange, afterOrange)
	}
	redEntries, _ := readFoxTraceFrom(trace2, traceOffset)
	sawSwapped := false
	for _, e := range redEntries {
		if !e.Reduced {
			t.Fatalf("减弱动态效果发送期间出现 reduced=false 记录: %+v", e)
		}
		if e.FoxH != 0 {
			t.Fatalf("减弱动态效果发送期间出现跳跃高度 foxH=%.2f", e.FoxH)
		}
		if e.Eyes == "happy" || e.Prop == "spark" {
			sawSwapped = true
		}
	}
	if !sawSwapped {
		t.Fatalf("减弱动态效果发送应观察到静态换表情: entries=%+v", redEntries)
	}
	t.Logf("reduced-motion real acceptance PASS: traceEntries=%d during=%d after=%d", len(redEntries), duringOrange, afterOrange)
	stop2()
}
