// types.go 定义 Vault 密钥/密文格式常量、不可读/损坏哨兵错误与可选主密钥托管后端接口。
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
	// ErrStoreCorrupted 表示 credentials.json 已存在但顶层 JSON 损坏或缺少 secrets 对象。
	ErrStoreCorrupted = errors.New("vault: credentials store corrupted")
	// ErrSecretUndecryptable 表示 credentials.json 里有密文，但用当前 vault.key 解不开（主密钥丢失或被换掉）。
	ErrSecretUndecryptable = errors.New("vault: saved keys cannot be decrypted with vault.key")
)

// KeyBackend 是可选的主密钥托管扩展接口；未注入时使用 <dataDir>/vault.key 0600 文件。
type KeyBackend interface {
	LoadKey(create bool) ([]byte, error)
}
