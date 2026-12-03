// Package vault 实现 Plume 的本地凭据加密存储（AES-256-GCM + HKDF-SHA256）：
// 1. 0600 原子硬链接建钥（vault.key），遇 I/O 权限错误绝不覆写、遇损坏密钥改名 .bad-<ts> 备份；
// 2. 与旧 Electron 版字节级兼容的 [12B IV | 16B AuthTag | Ciphertext] 密文布局；
// 3. 供应商密钥（v1:）与插件命名空间派生密钥（plume-sealed:v1:），支持只读旧版目录单向重加密导入。
package vault

import "errors"

const (
	// KeyBytes 是主密钥与 HKDF 派生子密钥的固定字节长度（256-bit）。
	KeyBytes = 32
	// IVBytes 是 AES-GCM 随机 nonce 长度（96-bit）。
	IVBytes = 12
	// TagBytes 是 AES-GCM 认证标签长度（128-bit）。
	TagBytes = 16

	// ProviderPrefix 是供应商凭据密文前缀（v1:<base64>）。
	ProviderPrefix = "v1:"
	// PluginPrefix 是插件密钥密文前缀（plume-sealed:v1:<base64>）。
	PluginPrefix = "plume-sealed:v1:"

	// pluginHKDFInfoPrefix 与旧版 Electron 严格一致（ASCII + 0x00 + pluginName）。
	pluginHKDFInfoPrefix = "plume plugin secrets\x00"
)

var (
	// ErrKeyUnreadable 表示 vault.key 因权限、锁占或 I/O 故障无法读取（绝不可新建密钥覆盖）。
	ErrKeyUnreadable = errors.New("vault: key file unreadable")
	// ErrKeyInvalid 表示 vault.key 已存在但字节长度不等于 KeyBytes。
	ErrKeyInvalid = errors.New("vault: key file invalid length")
	// ErrStoreUnreadable 表示 credentials.json 因非 ENOENT 的 I/O 错误无法读取。
	ErrStoreUnreadable = errors.New("vault: credentials store unreadable")
)

// KeyBackend 预留可选的系统钥匙串（Keychain / Credential Manager）主密钥托管扩展接口；
// 默认未配置时使用 <dataDir>/vault.key 0600 文件。
type KeyBackend interface {
	LoadKey(create bool) ([]byte, error)
}
