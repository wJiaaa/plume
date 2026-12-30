// Package documents 提供纯 Go 零 cgo 的办公文档（Word / Excel / PPT / ODF）与 SQLite 只读预览解析门面。
// 本包属于 L0 基础设施层，零 GUI 依赖，按职责拆分为 ooxml（共享底座）、sheet（表格）、word、ppt 四个无环子包，并由根包统一执行 64 MiB、5s 超时与输出预算硬门卫。
package documents
