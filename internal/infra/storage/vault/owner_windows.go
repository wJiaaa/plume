// owner_windows.go 在 Windows 上把密钥文件的访问权限收紧到当前用户：0600 在 Windows 上不起作用，权限来自所在目录，
// 数据目录被 PLUME_MYGO_HOME 指到共享位置时，别的账号就能读到主密钥。
package vault

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// restrictToOwner 只留当前用户、系统和管理员的权限，并断开从目录继承的权限。
func restrictToOwner(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("vault: read current user: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return fmt.Errorf("vault: build file permissions: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("vault: build file permissions: %w", err)
	}
	return windows.SetNamedSecurityInfo(
		path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil,
	)
}
