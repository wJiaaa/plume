// security_l1_regression_test.go 回归验证 [L1-04] 审批引擎三处硬绕过修复：IsSafeDataDirCopyOut、CommandWriteTargets cd 追踪与严格只读选项白名单。
package approval

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"plume/internal/core/workspace"
)

func TestL104_SafeDataDirCopyOutStrictChecks(t *testing.T) {
	ws := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	subDir := filepath.Join(dataDir, "plugins")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nonSecret := filepath.Join(dataDir, "projects.json")
	if err := os.WriteFile(nonSecret, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dataDir, "credentials.json")
	if err := os.WriteFile(secret, []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(ws, "backup.json")
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	// 1. 合法单普通非密钥文件拷贝应放行。
	if !IsSafeDataDirCopyOut("cp "+nonSecret+" "+outFile, scope) {
		t.Fatal("普通单非密钥文件只读备份应被 IsSafeDataDirCopyOut 放行")
	}
	if !IsSafeDataDirCopyOut("cp -p "+nonSecret+" "+outFile, scope) {
		t.Fatal("带 -p 标志的普通单非密钥文件只读备份应被放行")
	}

	// 2. 严禁 -r / -R / -a / -L / -H 与 --* 递归或解软链标志。
	for _, flag := range []string{"-r", "-R", "-a", "-L", "-H", "-rp", "--recursive", "--archive"} {
		cmd := "cp " + flag + " " + nonSecret + " " + outFile
		if IsSafeDataDirCopyOut(cmd, scope) {
			t.Errorf("IsSafeDataDirCopyOut 必须拒绝标志 %s：%s", flag, cmd)
		}
	}

	// 3. 拒绝 DataDir 根目录、子目录、敏感文件、通配符与不存在路径。
	for _, badSrc := range []string{
		dataDir,
		subDir,
		secret,
		filepath.Join(dataDir, "*"),
		filepath.Join(dataDir, "missing.json"),
	} {
		cmd := "cp " + badSrc + " " + outFile
		if IsSafeDataDirCopyOut(cmd, scope) {
			t.Errorf("IsSafeDataDirCopyOut 必须拒绝危险/非普通文件源：%s", cmd)
		}
	}

	// 4. 拒绝指向敏感文件的软链（包括直接软链与祖先目录软链）。
	if runtime.GOOS != "windows" {
		symToSecret := filepath.Join(dataDir, "alias.json")
		if err := os.Symlink(secret, symToSecret); err != nil {
			t.Fatal(err)
		}
		if IsSafeDataDirCopyOut("cp "+symToSecret+" "+outFile, scope) {
			t.Fatal("IsSafeDataDirCopyOut 必须拒绝符号链接源路径")
		}
		// cp -a <dataDir> <out> 按硬红线三档分流：完全访问直接执行，帮我批准自动拦下，请求批准强制人工确认。
		cpAll := "cp -a " + dataDir + " " + outFile
		for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionFull} {
			requireBashRedline(t, EvaluateBash(scope, cpAll, perm, false, false, ""), perm, cpAll)
		}
	}
}

func TestL104_CommandWriteTargetsTracksCDAndFailClosedUnknown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "proj")
	dataDir := filepath.Join(home, ".plume-mygo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	mustBlock := []string{
		`cd ~ && echo evil >> .zshrc`,
		`cd && echo evil >> .bashrc`,
		`cd /etc && tee hosts`,
		`cd /etc && echo 127.0.0.1 evil >> hosts`,
		`cd $UNKNOWN_DIR && echo evil >> .zshrc`,
		`cd - && tee .zshrc`,
		`popd && echo evil > .profile`,
		`cd ~/.plume-mygo && echo '{}' > projects.json`,
	}
	for _, cmd := range mustBlock {
		r := AssessCommand(cmd, scope, PermissionAuto)
		if !r.Risky {
			t.Errorf("cd 追踪写目标绕过未被拦截：%s", cmd)
		}
	}

	// 验证 cd ~/.plume-mygo 后的写入命中 DataDir 硬红线：完全访问直接执行，帮我批准自动拦下，请求批准强制人工确认。
	cdWrite := `cd ~/.plume-mygo && echo '{}' > projects.json`
	for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionFull} {
		requireBashRedline(t, EvaluateBash(scope, cdWrite, perm, false, false, ""), perm, cdWrite)
	}

	// 合法工作区内 cd + 写入不应被误杀。
	sub := filepath.Join(ws, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := AssessCommand(`cd sub && echo ok > out.txt`, scope, PermissionAuto); r.Risky {
		t.Fatalf("工作区内正常 cd sub && echo ok > out.txt 不应被误拦：%+v", r)
	}
}

func TestL104_StrictReadOnlyOptionWhitelistBlocksGNUAbbreviations(t *testing.T) {
	mustReject := []string{
		`sed --in 's/a/b/' file.txt`,
		`sed --in=bak 's/a/b/' file.txt`,
		`sed --fi=evil.sed file.txt`,
		`sed --file=evil.sed file.txt`,
		`sed --ex='1e id' file.txt`,
		`sed --ex '1e id' file.txt`,
		`sed --unknown-opt '1p' file.txt`,
		`sed -z -x '1p' file.txt`,
		`sort --out=pwn.txt file.txt`,
		`sort --ou=pwn.txt file.txt`,
		`sort --out pwn.txt file.txt`,
		`sort --compress-program=sh file.txt`,
		`sort --files0-from=list.txt`,
		`rg --pr=evil foo .`,
		`rg --pre=evil foo .`,
		`rg --unknown-flag foo .`,
		`fd --ex rm`,
		`fd --exe rm`,
		`fd --exec-b rm`,
		`fd --unknown-flag .`,
		`yq --in '.a=1' cfg.yml`,
		`yq --inp '.a=1' cfg.yml`,
		`yq -s '.[]' cfg.yml`,
		`yq --split-exp '.[]' cfg.yml`,
		`yq --unknown-flag '.a' cfg.yml`,
	}
	for _, cmd := range mustReject {
		if IsReadOnlyCommand(cmd) {
			t.Errorf("危险/缩写/未知选项绝不可判为只读：%s", cmd)
		}
	}

	mustAllow := []string{
		`sed -n '1,20p' main.go`,
		`sed -E --quiet -e 's/foo/bar/g' main.go`,
		`sed --expression='1,5p' -- main.go`,
		`sort -u -k1,1 -t: file.txt`,
		`sort --unique --numeric-sort --reverse file.txt`,
		`rg -n --hidden --glob '*.go' -C 2 "func main" internal/`,
		`fd -t f -e go --max-depth 3 internal/`,
		`yq -o json '.metadata.name' pod.yaml`,
	}
	for _, cmd := range mustAllow {
		if !IsReadOnlyCommand(cmd) {
			t.Errorf("合法常用只读命令不应被白名单误杀：%s", cmd)
		}
	}
}
