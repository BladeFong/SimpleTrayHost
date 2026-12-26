# Releasing

本仓库是公开的 canonical 仓库，开发文档与过程文档随仓库一起维护；不再使用“导出公开树”流程。

## 前置条件

- 所有改动已提交到 `main`；
- `host/` 下 `go test ./...` 通过；
- `bindings/kotlin/` 下 Gradle 测试通过；
- GitHub 远端为 `origin`（`https://github.com/BladeFong/SimpleTrayHost.git`）。

## 1. 测试

```bash
cd host
go vet ./...
go test ./...
cd ../bindings/kotlin
./gradlew test
```

## 2. 提交

在 `main` 上提交变更：

```bash
git switch main
git add <具体文件路径>
git commit -m "提交信息"
git push origin main
```

## 3. 打标签并发布

发布前确认 `CHANGELOG.md` 已有对应版本日期段。Release 工作流在推送 `v*` 标签时触发：

```bash
git tag -a vX.Y.Z -m "vX.Y.Z"
git push origin vX.Y.Z
```

工作流使用 `CGO_ENABLED=0` 构建：

- `simple-tray-host-windows-amd64.bin`
- `simple-tray-host-linux-amd64`
- `simple-tray-host-linux-arm64`
- `simple-tray-host-darwin-amd64`
- `simple-tray-host-darwin-arm64`
- `SHA256SUMS.txt`

Windows 产物使用 `.bin` 后缀，避免用户在绿色运行包中直接双击运行；它仍是 PE 可执行文件，集成方需以完整路径通过子进程方式启动（如 `ProcessBuilder` 或 `CreateProcess`）。

如需覆盖同版本资产，可手动运行 Release 工作流并使用 `workflow_dispatch`；已有 Release 会通过 `gh release upload --clobber` 更新。

## 4. 验证

- Release 包含全部预期资产；
- 下载后 `sha256sum -c SHA256SUMS.txt` 通过；
- 标签指向预期提交；
- README 中的仓库地址与 CI badge 正确。

## 版本约定

遵循语义化版本。`ready.protocol` 是公开契约的一部分：新增消息为次版本，改变既有语义为主版本。
