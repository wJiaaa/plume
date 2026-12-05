package plugincli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLIInitBuildSignCheckPackInstallAndLinkEndToEnd(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Clean(filepath.Join(wd, "..", "..", "..", "pkg"))

	plugDir := filepath.Join(t.TempDir(), "hello-sample")
	dataDir := t.TempDir()
	keyPrefix := filepath.Join(t.TempDir(), "devkey")

	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := Run(args, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// 1. init（指向本仓 pkg 以支持完全离线构建）
	if out, errOut, code := run("init", "--id", "com.example.hello", "--name", "Hello Plugin", "--sdk-replace", pkgDir, plugDir); code != 0 {
		t.Fatalf("init 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 2. sign --gen-key 生成 Ed25519 密钥对
	if out, errOut, code := run("sign", "--gen-key", keyPrefix); code != 0 {
		t.Fatalf("gen-key 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 3. build 零 cgo 编译并自动回写 SHA-256 与 dist/build.json
	if out, errOut, code := run("build", "--sdk-version", "1.1.0", plugDir); code != 0 {
		t.Fatalf("build 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 4. sign 签发 manifest.sig
	if out, errOut, code := run("sign", "--key", keyPrefix+".priv", "--key-id", "dev-k1", plugDir); code != 0 {
		t.Fatalf("sign 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 5. check --require-sig 校验 manifest + SHA-256 + manifest.sig
	if out, errOut, code := run("check", "--require-sig", plugDir); code != 0 || !strings.Contains(out, "com.example.hello") {
		t.Fatalf("check 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 6. pack 输出 tar.gz 与 release.json，并验证删掉 README.md 时给出提醒但不阻断
	_ = os.Remove(filepath.Join(plugDir, "README.md"))
	out, errOut, code := run("pack", plugDir)
	if code != 0 || !strings.Contains(errOut, "README.md") {
		t.Fatalf("pack 应成功并在缺 README 时提示：code=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(plugDir, "release", "com.example.hello", "release.json")); err != nil {
		t.Fatalf("缺少 release.json：%v", err)
	}

	// 7. install 安装至 <DataDir>/local-plugins/<id>
	if out, errOut, code := run("install", "--data-dir", dataDir, plugDir); code != 0 {
		t.Fatalf("install 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "local-plugins", "com.example.hello", "manifest.json")); err != nil {
		t.Fatalf("install 未落盘到 local-plugins：%v", err)
	}

	// 8. link 生成 <DataDir>/bin/plume-plugin[.cmd]
	if out, errOut, code := run("link", "--data-dir", dataDir, plugDir); code != 0 {
		t.Fatalf("link 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	shim := filepath.Join(dataDir, "bin", "plume-plugin")
	if runtime.GOOS == "windows" {
		shim += ".cmd"
	}
	if _, err := os.Stat(shim); err != nil {
		t.Fatalf("link 未生成命令入口 %s：%v", shim, err)
	}

	// 9. 篡改二进制后 check 必须拦截失败。
	target := runtime.GOOS + "-" + runtime.GOARCH
	binPath := filepath.Join(plugDir, "bin", target, "plugin")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	if err := os.WriteFile(binPath, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := run("check", plugDir); code == 0 || !strings.Contains(errOut, "SHA-256") {
		t.Fatalf("篡改二进制后 check 必须拦截：code=%d err=%s", code, errOut)
	}

	// 10. 安全回归测试：build 拦截路径穿越目标、gen-key 拒绝覆写已有私钥、link 单引号防命令注入。
	if _, _, code := run("build", "--os", "../../evil", "--arch", "amd64", plugDir); code == 0 {
		t.Fatal("build 必须拦截非法目标平台路径穿越")
	}
	if _, _, code := run("sign", "--gen-key", keyPrefix); code == 0 {
		t.Fatal("gen-key 必须拒绝覆写已存在的私钥文件")
	}
	if runtime.GOOS != "windows" {
		trickyBin := filepath.Join(t.TempDir(), "bin$(id)'test")
		if err := os.WriteFile(trickyBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		linkData := t.TempDir()
		if _, errOut, code := run("link", "--data-dir", linkData, "--bin", trickyBin); code != 0 {
			t.Fatalf("link 合法特殊字符路径失败：%s", errOut)
		}
		shimRaw, err := os.ReadFile(filepath.Join(linkData, "bin", "plume-plugin"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(shimRaw), `'\''`) || strings.Contains(string(shimRaw), `exec "`) {
			t.Fatalf("link 生成的 sh 脚本必须使用单引号防命令注入：%s", string(shimRaw))
		}
	}
}
