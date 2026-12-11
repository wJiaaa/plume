# 注释与本地化规范

编写或修改代码前必须读取本规范（不以是否计划改动注释为条件）；评审注释时也必须读取。注释的目标是保留代码本身看不出来的职责边界、设计意图、锁/线程所有权、失败原子性与非显而易见的不变量；能通过清晰命名、类型与结构表达的内容，优先改代码本身。

## 强制门禁约束（CI 机械检查：`check-backend-contracts.sh`）

- **包级 GoDoc 全覆盖（B5）**：`pkg/**` 与 `internal/**` 下每个非生成生产 Go 包都必须有紧邻 `package <name>` 的中文包级注释，说明包职责与依赖边界。
- **纯净 `doc.go`（B5）**：优先使用独立 `doc.go` 承载包注释；**任何 `doc.go` 的 `ast.File.Decls` 必须为 0**，严禁在 `doc.go` 中塞入 `type`、`func`、`var`、`const` 代码声明。
- **文件头职责注释**：每个生产 `.go` 文件顶部用 1–3 行中文注释说明该文件的单一职责与核心入口。
- **跨包导出 GoDoc**：所有跨包导出的类型、常量、函数与方法必须提供规范中文 GoDoc 注释（以符号名开头或清晰说明契约）。
- **L3 本地化单一事实源（B6）**：`internal/app/**` 的界面文案统一走 `internal/infra/locales` 响应式词条，严禁定义含 ≥ 15 个 `string` 字段的静态 `Labels` 透传结构体，严禁编写 `pickExtText` 类内联双语分支函数。

## 什么时候必须写局部注释

除上述包/文件/导出符号注释外，命中以下场景时必须在代码旁解释 **WHY**：

- **线程与锁所有权**：主线程 `state.App` 访问边界、后台 goroutine 到 `Window.Update`/`c.Post` 的切换点、`state.Runtime` 或 `actor` 串行边界。
- **MyGo 运行时陷阱与防御守卫**：`ui.Watch` 首帧跳过守卫、`ui.OnFrame` 返回值续帧原因、嵌套 `Placer` 滚动锁、`Peek()` 配 `RepaintOn`、`Modal()` 退场门控等。
- **失败原子性与一致性边界**：`atomicfile` 写盘顺序、SQLite 事务/只读连接分离、多步清理顺序、防竞态世代号（`gen` / `OpGen`）。
- **安全与隔离边界**：沙箱路径放行理由、SSRF/路径穿越/软链防御、签名验真或 Steward 提权拦截。
- **刻意忽略错误**：确属无害忽略的 `_ = fn(...)` 必须紧邻注明原因，不得静默吞错。
- **刻意业务取舍与边界上限**：有已知上限的简化、防回退取舍或协议约束，注明边界值与来源。

## 注释怎么写

- 使用简洁准确的简体中文；代码标识符、命令、路径、协议字段、第三方 API 与错误码保持原文。
- 写在最靠近被解释代码的位置，优先用「因为 X，所以这里做 Y」句式。
- 不写复述代码的废话注释（如 `// 设置宽度为 10`）；不留注释掉的旧代码。
- `TODO` 必须写明具体阻塞条件或关联的 Issue/Requirement 编号。
- 避免 `≥ 2` 个位置布尔参数；优先用具名 `Options`/`Spec` 结构体自解释。

## Go 注释模板

```go
// FileName 承载 <一句话单一职责>，核心入口为 ExportedFunc。
package mypkg

// ExportedFunc 说明整体业务/技术契约，不复述函数名与参数类型。
// 说明调用前提（如须在主线程调用）、并发所有权或失败原子性边界。
func ExportedFunc(ctx context.Context, opts Options) error {
	// 因为 [并发/一致性/MyGo 生命周期原因]，所以这里必须先执行 [操作 A]。
	if err := stepA(ctx); err != nil {
		return err
	}

	// 因为 [安全/业务边界例外]，所以此处直接短路返回。
	if opts.SkipB {
		return nil
	}

	return stepB(ctx)
}
```

简单局部 getter、短小 formatter 或无额外契约的私有辅助函数不强套模板、不堆砌冗长注释。

## 改代码时怎么检查

- 新增包是否配齐纯净 `doc.go`（零代码声明）或紧邻 `package` 的包级中文注释。
- 新增或修改的生产文件顶部是否有 1–3 行职责说明；跨包导出符号 GoDoc 是否同步。
- 修改条件、线程边界、协议或状态后，旁边旧注释是否同步更新；删除代码后失效注释是否一并删净。
- 本次 `internal/app/**` 改动是否全走 `internal/infra/locales`，未新增硬编码中文 `Labels` 或内联双语判断。
- 校验命令：`make check-backend-contracts`（核验 B5/B6）与 `GOWORK=off CGO_ENABLED=0 go tool mygo i18n check`。

## 事实来源

- `scripts/ci/check-backend-contracts.sh`（B5、B6）
- `internal/infra/locales/`
- `docs/features/backend-data-and-pure-mygo10-architecture.md`（第七、八章）
- 相关 rule：[`tech/code-readability.md`](./tech/code-readability.md)、[`tech/mygo-runtime.md`](./tech/mygo-runtime.md)
