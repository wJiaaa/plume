//go:build windows

package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

func TestWindowsAppContainerProfileNameSanitizationAndDeterminism(t *testing.T) {
	a1 := appContainerProfileName("com.plume.demo")
	a2 := appContainerProfileName("com.plume.demo")
	if a1 != a2 {
		t.Fatalf("相同 pluginID 必须生成确定性 Profile 名称：%q != %q", a1, a2)
	}
	if !strings.HasPrefix(a1, appContainerProfilePrefix) {
		t.Fatalf("Profile 名称缺少前缀 %q：%q", appContainerProfilePrefix, a1)
	}
	if len(a1) > 64 {
		t.Fatalf("Profile 名称超长（Win32 上限 64）：len=%d name=%q", len(a1), a1)
	}

	// 特殊字符清洗与哈希抗碰撞（避免 com.a/b 与 com.a:b 冲突）。
	c1 := appContainerProfileName("com.a/b")
	c2 := appContainerProfileName("com.a:b")
	if c1 == c2 {
		t.Fatalf("不同 pluginID 不应碰撞为同一 AppContainer Profile：%q", c1)
	}

	// 超长 ID 与全符号 ID 均须满足合法字符集且总长度 <= 64。
	cases := []string{
		strings.Repeat("verylongpluginsegment.", 8),
		"///:::***",
		"com.example.my-plugin_v2",
	}
	for _, id := range cases {
		got := appContainerProfileName(id)
		if len(got) > 64 || !strings.HasPrefix(got, appContainerProfilePrefix) {
			t.Fatalf("非法 Profile 名称：id=%q got=%q (len=%d)", id, got, len(got))
		}
		for i := 0; i < len(got); i++ {
			ch := got[i]
			valid := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
				(ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-'
			if !valid {
				t.Fatalf("Profile 名称包含非法字符 %q：%q", ch, got)
			}
		}
	}
}

func TestWindowsLaunchCommandNativeAndNode(t *testing.T) {
	stagedBin := `C:\Users\demo\AppData\Local\Plume\staging\plugin.exe`
	exe, args, cmdLine, err := buildWindowsLaunchCommand(
		pluginapi.RuntimeNativeBin,
		stagedBin,
		"",
		pluginhost.LaunchPolicy{},
	)
	if err != nil {
		t.Fatalf("RuntimeNativeBin 命令行构建失败：%v", err)
	}
	if exe != stagedBin || len(args) != 1 || args[0] != stagedBin {
		t.Fatalf("RuntimeNativeBin 应直接执行 staged 二进制：exe=%q args=%v", exe, args)
	}
	if strings.Contains(cmdLine, "--jitless") {
		t.Fatalf("RuntimeNativeBin 不应携带 Node 参数：%q", cmdLine)
	}

	nodeBin := `C:\Program Files\Plume\runtimes\node-22\node.exe`
	stagedScript := `C:\Users\demo\staging\dist\index.mjs`
	exe, args, cmdLine, err = buildWindowsLaunchCommand(
		pluginapi.RuntimeNode,
		stagedScript,
		nodeBin,
		pluginhost.LaunchPolicy{MaxMemoryBytes: 384 * 1024 * 1024},
	)
	if err != nil {
		t.Fatalf("RuntimeNode 命令行构建失败：%v", err)
	}
	if exe != nodeBin {
		t.Fatalf("RuntimeNode 可执行文件期望 %q，got=%q", nodeBin, exe)
	}
	wantArgs := []string{
		nodeBin,
		"--jitless",
		"--max-old-space-size=384",
		"--no-addons",
		"--disallow-code-generation-from-strings",
		stagedScript,
	}
	if len(args) != len(wantArgs) {
		t.Fatalf("RuntimeNode 参数个数不符：got=%v want=%v", args, wantArgs)
	}
	for i := range wantArgs {
		if args[i] != wantArgs[i] {
			t.Fatalf("RuntimeNode 参数[%d] 不符：got=%q want=%q", i, args[i], wantArgs[i])
		}
	}
	if !strings.Contains(cmdLine, `"C:\Program Files\Plume\runtimes\node-22\node.exe"`) || !strings.Contains(cmdLine, "--jitless") {
		t.Fatalf("RuntimeNode 命令行转义不符合预期：%q", cmdLine)
	}

	// 默认内存未指定时回落 256 MiB。
	_, defaultArgs, _, err := buildWindowsLaunchCommand(
		pluginapi.RuntimeNode,
		stagedScript,
		nodeBin,
		pluginhost.LaunchPolicy{},
	)
	if err != nil {
		t.Fatalf("默认内存 RuntimeNode 构建失败：%v", err)
	}
	if defaultArgs[2] != "--max-old-space-size=256" {
		t.Fatalf("默认 Node 内存上限应为 256 MiB，got=%q", defaultArgs[2])
	}

	// 缺失托管 Node 路径必须 fail-closed。
	if _, _, _, err := buildWindowsLaunchCommand(pluginapi.RuntimeNode, stagedScript, "", pluginhost.LaunchPolicy{}); err == nil {
		t.Fatal("RuntimeNode 缺失 node 路径时必须报错")
	}
}

func TestWindowsSecurityCapabilitiesNetworkIsolation(t *testing.T) {
	if err := probeAppContainerAPIs(); err != nil {
		t.Skipf("当前 Windows 环境缺少 AppContainer API：%v", err)
	}
	sid, err := windows.CreateWellKnownSid(windows.WinBuiltinAnyPackageSid)
	if err != nil {
		t.Fatalf("构造测试 SID 失败：%v", err)
	}

	// 默认断网：零 Capability，严禁包含 INTERNET_CLIENT。
	noNetCaps, cleanupNoNet, err := buildSecurityCapabilities(sid, false)
	if err != nil {
		t.Fatalf("buildSecurityCapabilities(allowNetwork=false) 失败：%v", err)
	}
	defer cleanupNoNet()
	if noNetCaps.raw.CapabilityCount != 0 || noNetCaps.raw.Capabilities != nil || len(noNetCaps.caps) != 0 {
		t.Fatalf("默认断网模式必须传零 Capability，got count=%d caps=%v", noNetCaps.raw.CapabilityCount, noNetCaps.caps)
	}
	if noNetCaps.hasInternetClient() {
		t.Fatal("默认断网模式严禁包含 WinCapabilityInternetClientSid")
	}
	if noNetCaps.attrList == nil || noNetCaps.attrList.List() == nil {
		t.Fatal("PROC_THREAD_ATTRIBUTE_LIST 未初始化")
	}

	// 显式允许网络：仅附加 WinCapabilityInternetClientSid 且启用 SE_GROUP_ENABLED。
	netCaps, cleanupNet, err := buildSecurityCapabilities(sid, true)
	if err != nil {
		t.Fatalf("buildSecurityCapabilities(allowNetwork=true) 失败：%v", err)
	}
	defer cleanupNet()
	if netCaps.raw.CapabilityCount != 1 || netCaps.raw.Capabilities == nil || len(netCaps.caps) != 1 {
		t.Fatalf("AllowNetwork=true 期望恰好 1 项 Capability，got count=%d len=%d", netCaps.raw.CapabilityCount, len(netCaps.caps))
	}
	if netCaps.caps[0].Attributes != windows.SE_GROUP_ENABLED || netCaps.caps[0].Sid == nil {
		t.Fatalf("Capability SID 或 Attributes 配置错误：%+v", netCaps.caps[0])
	}
	if !netCaps.hasInternetClient() {
		t.Fatal("AllowNetwork=true 必须包含 WinCapabilityInternetClientSid")
	}

	// 验证释放回调幂等。
	cleanupNoNet()
	cleanupNoNet()
	cleanupNet()
	cleanupNet()

	if _, _, err := buildSecurityCapabilities(nil, false); err == nil {
		t.Fatal("nil SID 必须被 buildSecurityCapabilities 拒绝")
	}
}

func TestWindowsJobLimitsACLMasksAndAvailable(t *testing.T) {
	// 验证 Job Object 限额：默认 256 MiB、KILL_ON_JOB_CLOSE、AllowSubprocs=false 时单进程硬限。
	infoNoSub := buildWindowsJobLimitInfo(pluginhost.LaunchPolicy{AllowSubprocs: false})
	if infoNoSub.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
		t.Fatal("Job Object 必须开启 JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE")
	}
	if infoNoSub.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS == 0 ||
		infoNoSub.BasicLimitInformation.ActiveProcessLimit != 1 {
		t.Fatalf("AllowSubprocs=false 必须设置 ActiveProcessLimit=1，got flags=0x%x limit=%d",
			infoNoSub.BasicLimitInformation.LimitFlags, infoNoSub.BasicLimitInformation.ActiveProcessLimit)
	}
	if infoNoSub.ProcessMemoryLimit != uintptr(defaultWindowsMaxMemBytes) || infoNoSub.JobMemoryLimit != uintptr(defaultWindowsMaxMemBytes) {
		t.Fatalf("默认内存上限应为 256 MiB，got proc=%d job=%d", infoNoSub.ProcessMemoryLimit, infoNoSub.JobMemoryLimit)
	}

	infoWithSub := buildWindowsJobLimitInfo(pluginhost.LaunchPolicy{
		AllowSubprocs:  true,
		MaxMemoryBytes: 128 * 1024 * 1024,
	})
	if infoWithSub.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS != 0 {
		t.Fatal("AllowSubprocs=true 不应设置单进程 ActiveProcessLimit 限制")
	}
	if infoWithSub.ProcessMemoryLimit != uintptr(128*1024*1024) {
		t.Fatalf("自定义内存上限未生效：got=%d", infoWithSub.ProcessMemoryLimit)
	}

	// 验证 ACL 掩码精确区分只读执行与读写执行。
	roMask := accessMaskForAppContainer(false)
	if roMask != windows.GENERIC_READ|windows.GENERIC_EXECUTE || roMask&windows.GENERIC_WRITE != 0 {
		t.Fatalf("只读目录 ACL 掩码违规：0x%x", roMask)
	}
	rwMask := accessMaskForAppContainer(true)
	if rwMask != windows.GENERIC_READ|windows.GENERIC_WRITE|windows.GENERIC_EXECUTE {
		t.Fatalf("可写目录 ACL 掩码违规：0x%x", rwMask)
	}

	// 验证默认启动器在现代 Windows 上为 *windowsAppContainerLauncher 且 Available() 与探测结果一致。
	launcher := DefaultLauncher()
	winLauncher, ok := launcher.(*windowsAppContainerLauncher)
	if !ok {
		t.Fatalf("Windows DefaultLauncher 必须返回 *windowsAppContainerLauncher，got=%T", launcher)
	}
	wantAvail := probeAppContainerAPIs() == nil
	if winLauncher.Available() != wantAvail {
		t.Fatalf("Available() 与 API 探测结果不一致：got=%v want=%v", winLauncher.Available(), wantAvail)
	}

	// 验证 API 缺失时 fail-closed 返回 isolation_unavailable（零 PID）。
	broken := &windowsAppContainerLauncher{apiErr: errors.New("missing CreateAppContainerProfile")}
	if broken.Available() {
		t.Fatal("缺失关键 Win32 API 时 Available() 必须返回 false")
	}
	ch, err := broken.Launch(context.Background(), pluginhost.VerifiedImage{PluginID: "com.plume.demo"}, pluginhost.LaunchPolicy{})
	if ch != nil {
		t.Fatalf("不可用启动器绝不可返回 Child，got=%v", ch)
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeIsolationUnavailable {
		t.Fatalf("缺失 API 时必须 fail-closed 返回 isolation_unavailable，got=%v", err)
	}
}

func TestWindowsEnvBlockSortedAndDoubleNullTerminated(t *testing.T) {
	block, err := buildWindowsEnvBlock([]string{
		"Z_KEY=last",
		"a_key=first",
		"A_KEY=override",
		"BAD=x\x00y",
		"INVALID_NO_EQ",
	})
	if err != nil {
		t.Fatalf("buildWindowsEnvBlock 失败：%v", err)
	}
	if len(block) < 2 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatalf("Unicode 环境块必须以双 NUL 结尾：len=%d tail=%v", len(block), block[max(0, len(block)-4):])
	}
	// 解码各段核对顺序与去重。
	var parts []string
	start := 0
	for i := 0; i < len(block)-1; i++ {
		if block[i] == 0 {
			if i > start {
				parts = append(parts, windows.UTF16ToString(block[start:i]))
			}
			start = i + 1
		}
	}
	if len(parts) != 2 || parts[0] != "A_KEY=override" || parts[1] != "Z_KEY=last" {
		t.Fatalf("环境块排序或去重不符合预期：%v", parts)
	}
}
