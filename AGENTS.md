# simple-tray-host — Agent 指南

## 项目概述

配置驱动的原生系统托盘宿主，语言无关，通过 stdio + JSON Lines 与父进程通信。
宿主实现：Go 1.25+，依赖 `gogpu/systray`，纯 Go 零 CGO。

## 核心约束

- **不引入 CGO**。`gogpu/systray` 的核心优势是纯 Go，任何修改都不得破坏这一点。
- **不修改 IPC 协议**。协议是 KMP/Rust/Python/Node 各绑定的契约，变更需同步更新所有绑定和文档。
- **宿主不管理通知图标缓存**。缓存由业务端负责，宿主只读路径。
- **不复制参考项目源码**（`gogpu/systray`、`getlantern/systray`、`dmikushin/tray`）。

## 目录约定

- `host/` — Go 宿主进程，唯一可执行产物
- `bindings/<lang>/` — 各语言绑定，遵循同一 IPC 协议
- `resources/common/` — 跨平台共享的配置模板和国际化资源
- `resources/<platform>/` — 平台特定资源

## 常用命令

```bash
# 运行宿主（开发模式，需手动喂入 JSON）
cd host && go run .

# 交叉编译（go.mod 位于 host/）
cd host && GOOS=darwin GOARCH=arm64 go build -o ../bin/simple-tray-host-macos-arm64 .

# 运行测试
cd host && go test ./...

# 代码检查
cd host && golangci-lint run
```

## 修改 IPC 协议时的检查清单

1. 更新 `docs/ipc-protocol.md`。
2. 同步更新已存在的绑定（当前为 `bindings/kotlin/`）的消息处理。
3. 更新 `docs/generation-prompt.md` 中的协议规范（保持历史一致性）。
4. 在 `CHANGELOG.md` 中记录协议版本变更。
5. 更新 `ready` 消息中的 `protocol` 字段。

## 参考文档

- 完整架构与生成提示词：`docs/generation-prompt.md`
- IPC 协议详细规范：`docs/ipc-protocol.md`（建议从生成提示词中抽出单独维护）

## 提交规范

遵循 Conventional Commits：
- `feat(host):` — 宿主进程新功能
- `feat(bindings/kotlin):` — Kotlin 绑定新功能
- `fix(host):` — 宿主 Bug 修复
- `docs:` — 文档更新
- `chore:` — 构建、依赖等