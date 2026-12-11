// Package vault 实现 Plume 的本地凭据加密存储（AES-256-GCM + HKDF-SHA256）：
// 1. 0600 原子硬链接建钥（vault.key），遇 I/O 权限错误绝不覆写、遇损坏密钥改名 .bad-<ts> 备份；
// 2. 与旧 Electron 版字节级兼容的 [12B IV | 16B AuthTag | Ciphertext] 密文布局；
// 3. 供应商密钥（v1:）与插件命名空间派生密钥（plume-sealed:v1:），支持只读旧版目录单向重加密导入。
package vault
