# Releasing

The public repository is an exported tree, not the internal development repository. Internal
maintainer documents (`RELEASING.md`, `AGENTS.md`) and process documents (`progress.md`,
`task_plan.md`, `findings.md`, `modules/`, `docs/code-review*`, `docs/superpowers/`,
`docs/generation-prompt.md`) must not be published. They are listed in `.gitattributes` with
`export-ignore`, so `git archive` omits them.

## Prerequisites

- All changes committed in the development repository.
- `go test ./...` passes in `host/`.
- `bindings/kotlin/` Gradle tests pass.
- A GitHub repository exists (default assumption in this document:
  `https://github.com/BladeFong/SimpleTrayHost`).

## 1. Test

```bash
cd host
go vet ./...
go test ./...
cd ../bindings/kotlin
./gradlew test
```

## 2. Export the public tree

```bash
cd /path/to/development/repository
scripts/export-public.sh /tmp/simple-tray-host-public
```

The destination must be empty and outside the repository. Review the exported tree:

```bash
find /tmp/simple-tray-host-public -maxdepth 2 -type f | sort
```

It must contain `LICENSE`, `README.md`, `README.zh-CN.md`, `host/`, `bindings/kotlin/`,
`resources/`, `docs/ipc-protocol.md`, and `.github/workflows/`. It must not contain
`progress.md`, `task_plan.md`, `findings.md`, `modules/`, or review reports.

## 3. Publish the initial tree

If the public repository is new:

```bash
cd /tmp/simple-tray-host-public
git init
git add .
git commit -m "chore: initial public release"
git branch -M main
git remote add origin https://github.com/BladeFong/SimpleTrayHost.git
git push -u origin main
```

For later releases, copy the new export over the public checkout, review the diff, commit, and push.

Do not push the internal repository directly: its history contains internal process documents even
if the current tree does not.

## 4. Tag and release

Before tagging, make sure `CHANGELOG.md` has a dated section for the version (for the first release,
`## [0.1.0] - 2026-12-10`) and that `[Unreleased]` is empty. The release workflow runs on any `v*`
tag:

```bash
cd /tmp/simple-tray-host-public
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

The workflow builds these assets with `CGO_ENABLED=0`:

- `simple-tray-host-windows-amd64.exe`
- `simple-tray-host-linux-amd64`
- `simple-tray-host-linux-arm64`
- `simple-tray-host-darwin-amd64`
- `simple-tray-host-darwin-arm64`
- `SHA256SUMS.txt`

## 5. Verify

- The Release contains all six assets.
- `sha256sum -c SHA256SUMS.txt` passes after downloading the binaries.
- The tag points at the intended commit.
- `README.md` still references the correct repository URL and CI badge.

## Versioning

Use semantic versioning. `ready.protocol` is part of the public contract; adding a message is a
minor version, changing existing semantics is a major version.
