// Package pullrequests 实现 plume.pull-requests 多平台拉取请求与代码托管的 L1 纯领域内核（零 GUI）。
// 涵盖 Vault 加密账号存储（"forge:" 前缀、零回显、防 vault.key 不可读误清空、停用暂停读取、退出删令牌）、
// 三分组 PR 聚合与筛选、审查提交校验、read_pull_request 只读 Agent 工具与 PR.md 临时目录生成。
package pullrequests
