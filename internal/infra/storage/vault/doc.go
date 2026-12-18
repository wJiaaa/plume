// Package vault 实现 Plume 的本地凭据加密存储（AES-256-GCM + HKDF-SHA256）：
//  1. 32 字节主密钥固定存放在数据目录的 0600 原子硬链接文件 vault.key，遇 I/O 权限错误绝不覆写。
//     因为安装版是 ad-hoc 签名（每次更新代码签名都会变），开发版与安装版又按不同应用标识各占一份
//     钥匙串条目却共用同一数据目录，所以主密钥不托管到系统钥匙串：否则各构建各持一把主密钥，
//     互相解不开对方写下的密文，已存的 API Key 与 SSH 主机库会整批「丢失」；
//     v0.3.11 曾这样托管过一版，那段时间写下的密文由 legacy.go 用当时的旧主密钥找回并迁回 vault.key；
//  2. 采用 [12B IV | 16B AuthTag | Ciphertext] AES-256-GCM 密文布局；
//  3. 供应商密钥（v1:）与插件命名空间 HKDF 派生密钥（plume-sealed:v1:）严格隔离。
package vault
