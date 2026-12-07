// Package procstdio 实现 Plume 插件协议 v2.1 的通用宿主代管子进程管道引擎（process.stdio）。
//
// 本包为外部插件提供跨平台白名单可执行文件解析、环境消毒与 NO_PROXY 硬化、三档沙箱隔离
// （workspace-write / read-only / none）、零行拆分原始分块 stdio 流、stderr 凭据脱敏、
// OS 级进程树回收（Unix 独立进程组 / Windows Job Object）、按插件所有权隔离及并发配额控制。
package procstdio
