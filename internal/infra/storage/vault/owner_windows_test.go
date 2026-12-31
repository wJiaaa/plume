package vault

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// 数据目录放在大家都能读的位置时，主密钥和密文也只有自己能读。
func TestSecretFilesIgnorePermissionsInheritedFromSharedFolder(t *testing.T) {
	dir := t.TempDir()
	shared, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := shared.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	everyoneCanRead := func(path string) bool {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(sd.String(), ";WD)")
	}
	probe := dir + `\probe.txt`
	if err := os.WriteFile(probe, nil, 0o600); err != nil || !everyoneCanRead(probe) {
		t.Fatalf("前提不成立：普通文件应继承到所有人可读，err=%v", err)
	}

	v := New(dir)
	if err := v.PutSecrets(map[string]string{"p": "sk-test"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{v.KeyFile(), v.CredentialsFile()} {
		if everyoneCanRead(path) {
			t.Errorf("%s 仍对所有人可读", path)
		}
	}
	// 旧版本留下的文件，读一次就收紧。
	for _, path := range []string{v.KeyFile(), v.CredentialsFile()} {
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			t.Fatal(err)
		}
	}
	reopened := New(dir)
	if got, err := reopened.Secrets(); err != nil || got["p"] != "sk-test" {
		t.Fatalf("收紧权限不能影响自己读：%v %v", got, err)
	}
	for _, path := range []string{v.KeyFile(), v.CredentialsFile()} {
		if everyoneCanRead(path) {
			t.Errorf("旧文件 %s 没有收紧", path)
		}
	}
}
