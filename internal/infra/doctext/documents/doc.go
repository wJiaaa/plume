// Package documents 提供纯 Go 零 cgo 的办公文档（Word / Excel / PPT / ODF）与 SQLite 只读预览解析内核。
// 本包属于 L0 基础设施层，零 GUI 依赖，兼容 CGO_ENABLED=0 与 Windows 交叉编译，并实施 64 MiB、5s 超时与输出预算硬门卫。
package documents
