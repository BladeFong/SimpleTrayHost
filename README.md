# SimpleTrayHost

[简体中文](README.zh-CN.md) | English

[![CI](https://github.com/BladeFong/SimpleTrayHost/actions/workflows/ci.yml/badge.svg)](https://github.com/BladeFong/SimpleTrayHost/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A language-agnostic native system tray **sidecar** for desktop applications. Pure Go, zero CGO,
single binary, JSON Lines over stdio.

Parent applications written in Kotlin/Compose Multiplatform, Rust, Python, Node.js, or any other
language keep their own UI event loop and spawn `simple-tray-host` as a private companion process.
The host owns the platform-native tray loop, renders a static menu described by `config.json`, and
exchanges newline-delimited JSON with the parent over stdin/stdout.

## Quick start

Requirements: Go 1.25+ to build; a desktop session to run.

```bash
git clone https://github.com/BladeFong/SimpleTrayHost.git
cd SimpleTrayHost/host
go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host .
../bin/simple-tray-host --config ../resources/common/config.json
```

The host prints a `ready` line to stdout and then waits for JSON Lines on stdin. In a real
integration the parent process owns stdin and keeps it open for the lifetime of the host.

Minimal parent integration with the Kotlin reference binding:

```kotlin
val tray = TrayHost.start(
    hostBinary = Path.of("runtime/simple-tray-host"),
    config = Path.of("resources/common/config.json"),
) { event ->
    when (event) {
        is TrayHost.Event.Click -> handleAction(event.id, event.checked)
        is TrayHost.Event.TrayError -> log.warn("${event.code}: ${event.message}")
        else -> Unit
    }
}

tray.awaitReady()
tray.notify("n1", "Service stopped", "The background service stopped.")
```

Other languages only need the protocol below; no SDK is required.

## Configuration

The host reads a single JSON file passed with `--config <path>`. Relative resource paths are resolved
against the config file's directory first. See
[`resources/common/config.schema.json`](resources/common/config.schema.json) for the full schema.

```json
{
  "$schema": "./config.schema.json",
  "icon": "icon.png",
  "iconDark": "icon-dark.png",
  "leftClick": "first",
  "tooltip": "MyApp background service",
  "menu": [
    { "text": "Open console", "url": "http://127.0.0.1:8080" },
    { "text": null },
    {
      "text": "Settings",
      "submenu": [
        { "id": "auto-start", "text": "Start with system", "checked": true },
        { "id": "check-update", "text": "Check for updates" }
      ]
    },
    { "text": null },
    { "id": "status", "text": "Status: running", "disabled": true },
    { "id": "exit-app", "text": "Quit" }
  ]
}
```

| Item kind | Fields | Behavior |
| :--- | :--- | :--- |
| URL launcher | `text`, `url` | Opens the URL in the default browser locally. No IPC event is emitted. |
| Checkbox | `id`, `text`, `checked` | Flips the native check state locally, then emits `click` with the new state. |
| Action | `id`, `text` | Emits `click` with the item id. |
| Disabled label | `id`, `text`, `disabled: true` | Non-interactive; useful for status summaries. |
| Separator | `"text": null` | Native separator. |
| Submenu | `text`, `submenu: [...]` | Expanded natively; no IPC event is emitted. |

Menu structure is intentionally static. Runtime messages can only update existing items, not add or
remove nodes. This keeps the native tree and the parent's view of it in sync.

### Icons

| Field | Description |
| :--- | :--- |
| `icon` | Required. PNG only. Use a source of at least 64×64 px for HiDPI displays. |
| `iconDark` | Optional Windows dark-theme variant; ignored on other platforms. |
| `template` | Optional. On macOS the icon is applied as a template image and rendered theme-aware. |
| `menu[].icon` | Optional. Static startup PNG icon for a menu item (relative to config or absolute; disallowed on separators). Missing or unreadable files degrade gracefully with a non-fatal `RESOURCE_NOT_FOUND`. |

A missing or empty icon does not block startup. The host reports a non-fatal `RESOURCE_NOT_FOUND`
after `ready` and logs a warning to stderr.

### Left click

The optional top-level string field `leftClick` configures the response to a single left-click on the
tray icon:

| Value | Description |
| :--- | :--- |
| omitted / `"first"` | Default. Triggers the first responsive top-level item (skipping separators, `disabled: true` items, display-only items, and submenu containers). |
| `"none"` | Disables the left-click response. |
| `<item id>` | Triggers the specified action or checkbox item (nested items are allowed); an unknown id fails startup with a fatal `CONFIG_ERROR`. |

Triggering behaves exactly like clicking the corresponding menu item: URL items open the default
browser locally (no IPC); action items emit `click`; checkbox items flip locally and emit `click` with
the new `checked` state; disabled targets are ignored. `"first"` and `"none"` are reserved and cannot
be used as target ids. This feature works on Windows and Linux; on macOS the status item opens the
native menu on click and ignores `leftClick`.

### Localization

Localization is opt-in through an `i18n` block:

```json
{
  "icon": "icon.png",
  "i18n": { "dir": "i18n", "default": "en-US" },
  "tooltip": "app.tooltip",
  "menu": [
    { "text": "menu.open-console", "url": "http://127.0.0.1:8080" },
    { "id": "exit-app", "text": "menu.quit" }
  ]
}
```

- `text` values and `tooltip` are treated as translation keys once `i18n` is present.
- `i18n.dir` (default `i18n`) holds one flat `<BCP47>.json` key/value file per language, resolved
  relative to the config file.
- Locale precedence: `--locale <tag>` > `i18n.locale`. If neither is set, no locale is selected;
  `i18n.default` and the original inline text are used as fallbacks. The host never auto-detects the
  system language.
- Fallback chain: exact locale match → language-only match (`zh-TW` may use any `zh-*`) → default
  locale → inline text.
- Missing or broken resource files degrade softly: the host keeps running and logs warnings.

`resources/common/i18n/` ships zh-CN, zh-TW, en-US, and ja-JP examples.

## IPC protocol

The complete normative specification is
[`docs/ipc-protocol.md`](docs/ipc-protocol.md) (Simplified Chinese). This section is a complete quick
reference for implementing a client.

Transport: newline-delimited UTF-8 JSON, one object per line. A trailing `\r` is tolerated. The
maximum line length is 64 KiB. stderr is reserved for host logs.

### Parent → host (stdin)

| Type | Example | Notes |
| :--- | :--- | :--- |
| `notify` | `{"type":"notify","id":"n1","title":"Stopped","body":"Service stopped.","urgency":"critical","timeout":5000}` | `id`, `title`, `body` required. `urgency`: `low`/`normal`/`critical`. `timeout` in ms; `0` means no auto-dismiss. Optional `expireAfter` (ms, protocol v3, Windows WinRT Toast only) controls Action Center retention; omitted/`0` leaves the system default. Replies `ack`. |
| `update` | `{"type":"update","id":"status","text":"Running on :8080","disabled":false}` | Updates an existing item's `text`, `checked`, and/or `disabled`. Replies `ack` or a non-fatal error. |
| `setLocale` | `{"type":"setLocale","id":"l1","locale":"zh-TW"}` | Protocol v2. Re-resolves menu and tooltip text without restarting. Replies `ack` or a non-fatal error. |
| `shutdown` | `{"type":"shutdown"}` | Graceful exit. |

> **Windows notification scope:** by default the host uses the classic `Shell_NotifyIconW` balloon
> API. When launched with `--aumid <id>`, it uses the WinRT `ToastNotificationManager` with that
> AppUserModelID and falls back to the classic path on failure; `notify.expireAfter` maps to WinRT
> `ExpirationTime` only on this WinRT path. It does not implement Windows App SDK
> `AppNotificationManager`. AUMID/shortcut registration is the integrator's responsibility;
> notification activation is handled by the registered application. The AUMID must already be
> registered: an unregistered or incorrect AUMID may be accepted by WinRT without showing a
> notification, and the host cannot reliably detect this and fall back.

### Host → parent (stdout)

| Type | Example | Notes |
| :--- | :--- | :--- |
| `ready` | `{"type":"ready","pid":12345,"protocol":3}` | Always the first message. `protocol` is currently `3`. |
| `click` | `{"type":"click","id":"auto-start","checked":true}` | Emitted for action and checkbox items only. `checked` is present for checkboxes. |
| `ack` | `{"type":"ack","ref":"notify","id":"n1"}` | `ref` is `notify`, `update`, or `setLocale`. |
| `error` | `{"type":"error","code":"ITEM_NOT_FOUND","message":"...","fatal":false}` | `fatal: true` means the host is about to exit. |

### Error codes

| Code | Fatal | Meaning |
| :--- | :--- | :--- |
| `CONFIG_ERROR` | yes | Missing or invalid config, duplicate ids. Host exits. |
| `INVALID_JSON` | no | Malformed JSON, missing required fields, or an invalid locale tag. The message is skipped. |
| `MESSAGE_TOO_LARGE` | no | A line exceeded 64 KiB and was discarded. |
| `UNKNOWN_TYPE` | no | Unknown `type`. Ignored. |
| `ITEM_NOT_FOUND` | no | `update` referenced an unknown item id. |
| `RESOURCE_NOT_FOUND` | no | Tray/notification icon unreadable, or `setLocale` target has no usable resource table. |
| `TRAY_INIT_FAILED` | yes | The native tray could not be registered (for example, no GUI session). |

### `setLocale` semantics

The host processes requests in order and replies with `ack` or a non-fatal `error`:

1. Normalized tag is empty (`C`, `POSIX`) → `INVALID_JSON`; menu unchanged.
2. Target equals the currently effective locale → no-op `ack`; no native rebuild.
3. Config has no `i18n` block → no-op `ack`.
4. Target has no exact or language-only resource match → `RESOURCE_NOT_FOUND`; menu unchanged.
5. Success → rebuild from the original config tree and in-memory resources, replace the native menu
   and tooltip, then `ack`.

Item ids are language-independent, so `update` messages still hit the new menu after a switch.
Dynamic attributes previously set through `update` are not preserved across `setLocale`; resend them
after the `ack` if needed.

Native menu replacement has upstream limitations on Windows (a modal context menu being open while
`setLocale` arrives) and macOS (AppKit main-thread dispatch). Linux is fully safe. Details are in the
protocol document.

## Integration

### Kotlin reference binding

[`bindings/kotlin`](bindings/kotlin) contains a dependency-free Kotlin/JVM client, also useful as a
reference for other languages. It requires JDK 17+.

```bash
cd bindings/kotlin
./gradlew test
```

```kotlin
val tray = TrayHost.start(
    hostBinary = Path.of("runtime/simple-tray-host"),
    config = Path.of("resources/common/config.json"),
    locale = "zh-CN",
) { event ->
    when (event) {
        is TrayHost.Event.Ready -> println("tray ready, protocol ${event.protocol}")
        is TrayHost.Event.Click -> if (event.id == "exit-app") app.exit()
        is TrayHost.Event.TrayError -> log.warn("${event.code}: ${event.message}")
        else -> Unit
    }
}

tray.awaitReady()
tray.notify("n1", "Service stopped", "The background service stopped.")
tray.updateItem("status", text = "Running on :8080")
tray.setLocale("l1", "zh-TW")
tray.close()
```

Binding notes:

- Events are delivered on a daemon thread. Do not block it; dispatch long work elsewhere.
- `notify`, `updateItem`, `setLocale`, and `shutdown` are thread-safe.
- `awaitReady()` blocks until the host sends `ready`.
- After `setLocale` returns `ack`, resend any dynamic `updateItem` state that should survive.
- On Windows, use a GUI launcher (`javaw`) or a native wrapper if the child console window matters.

`bindings/rust`, `bindings/python`, and `bindings/node` are not shipped yet. The protocol above is
small and stable; contributions are welcome.

### Packaging with the parent application

The host is a private runtime asset, not a second user-facing entry point.

- **Git submodule** — add this repository under `vendor/simple-tray-host` and build it in CI.
- **Pinned source tarball** — download a release tag during the build and compile it.
- **Prebuilt binaries** — download the matching binary from GitHub Releases; no Go toolchain needed
  on the build machine.

Ship the host inside the application's private runtime directory and create a shortcut only for the
main application. When spawning it on Windows, use `CREATE_NO_WINDOW` (or an equivalent
no-console flag) so no terminal window flashes.

Windows release artifacts use the `.bin` suffix so they cannot be launched by double-clicking. They
are still PE executables; spawn them by full path as a child process (for example with
`ProcessBuilder` or `CreateProcess`).

## Building and testing

All commands run from the `host` directory because that is where `go.mod` lives.

```bash
cd host

# Native build
go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host .

# Cross-compile
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-windows-amd64.bin .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-linux-amd64 .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-darwin-arm64 .

# Tests and vet
go vet ./...
go test ./...
```

CI runs `go vet` and `go test` on Windows, macOS, and Linux, cross-compiles all release targets, and
tests the Kotlin binding.

### Demo mode

A debug build with `-tags demo` embeds sample data and a mock parent, so the menu and notifications
can be inspected without an integration:

```bash
cd host
go build -tags demo -o ../bin/simple-tray-preview .
../bin/simple-tray-preview
```

Demo code is excluded from normal builds.

## How it works

Native tray APIs require the OS GUI event loop on the main thread. Frameworks such as Compose
Multiplatform, Qt, and SDL already own that thread. Embedding a tray library in-process creates two
competing event loops, which is especially fragile on macOS/Cocoa.

SimpleTrayHost moves the tray into a small process that owns the native loop. The parent keeps its
own loop, and the two communicate through a stable, language-neutral protocol.

```
┌─────────────────────────────────────────────────────────────┐
│ Parent process (Compose MP / Rust / Python / Node.js / ...) │
│                                                             │
│ 1. Business UI runs on the main thread                      │
│ 2. Spawns simple-tray-host as a silent child process        │
│ 3. Reads handshake and click events from stdout             │
│ 4. Sends notifications and item updates to stdin            │
└──────────────────────────────┬──────────────────────────────┘
                               │ stdio, JSON Lines
┌──────────────────────────────▼──────────────────────────────┐
│ simple-tray-host (dedicated native tray event loop)         │
│                                                             │
│ 1. Owns the Win32 / Cocoa / D-Bus event loop                │
│ 2. Renders the static menu tree from config.json            │
│ 3. Opens URL items in the default browser locally           │
│ 4. Reports action clicks as `click` events                  │
│ 5. Emits native notifications and acknowledges requests     │
│ 6. Exits immediately when the parent dies or stdin closes   │
└─────────────────────────────────────────────────────────────┘
```

## Features

- **Pure Go, zero CGO** — cross-compile Windows, macOS, and Linux without a C toolchain. Release
  binaries are built with `CGO_ENABLED=0`.
- **Small and fast** — stripped binaries are roughly 3–5 MB; cold start is in the millisecond range.
- **Process isolation** — the parent UI loop and the native tray loop never share a main thread.
- **Orphan-proof lifecycle** — stdin EOF or a broken pipe terminates the host immediately. On Linux
  the host also binds `PR_SET_PDEATHSIG`, so a killed parent cannot leave a tray icon behind.
- **Configuration-driven menu** — actions, URL launchers, checkboxes, separators, and nested
  submenus are declared statically and validated against a JSON Schema.
- **Targeted runtime updates** — change an existing item's text, checked state, or enabled state in
  O(1) without rebuilding the menu tree.
- **Native notifications** — title, body, urgency, icon path, timeout, and optional Windows Action
  Center `expireAfter`, with an `ack` after the request is dispatched. Windows optionally uses WinRT
  Toast when `--aumid` is provided.
- **Runtime localization** — explicit `--locale` / `i18n.locale` at startup and `setLocale` over IPC
  at runtime, with a deterministic fallback chain.
- **Windows polish** — PerMonitorV2 DPI awareness, active tray window reuse, dark-theme icon variant,
  and `NIIF_ERROR` presentation for critical notifications.
- **macOS template icons** — one monochrome asset adapts to light and dark menu bars.

## Platform support

| Platform | Native backend | Notes |
| :--- | :--- | :--- |
| Windows 10/11 | `Shell_NotifyIconW` (default); WinRT Toast (optional `--aumid`) | PerMonitorV2 DPI; light/dark icon variants |
| macOS | `NSStatusBar` | Template icon support; Notification Center |
| Linux | StatusNotifierItem over D-Bus | Requires an SNI host (KDE, GNOME with AppIndicator extension, etc.) |

A desktop session is required. On a headless machine the host exits with a fatal `TRAY_INIT_FAILED`
error.

## Repository layout

```
host/                 Go host process (the only executable artifact)
bindings/kotlin/      Kotlin/JVM reference client
resources/common/     Example config, JSON Schema, icons, i18n resources
docs/ipc-protocol.md  Normative IPC specification
.github/workflows/    CI and release automation
```

## Known limitations

- Menu structure is static by design; there is no runtime add/remove/subtree API.
- `setLocale` native replacement inherits the platform limitations of `gogpu/systray` v0.3.0 on
  Windows and macOS (see the protocol document).
- Linux requires a StatusNotifierItem host; minimal compositors without one will fail to show a tray.

## License

MIT. See [LICENSE](LICENSE).

The host is built on [`gogpu/systray`](https://github.com/gogpu/systray) (MIT). Notification and
D-Bus support use [`godbus/dbus`](https://github.com/godbus/dbus) (BSD-2-Clause) and
[`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (BSD-3-Clause). macOS FFI uses
[`go-webgpu/goffi`](https://github.com/go-webgpu/goffi) (MIT). Windows Toast/COM FFI uses
[`go-ole/go-ole`](https://github.com/go-ole/go-ole) (MIT).
