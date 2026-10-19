//go:build windows

package tray

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")

	winRunnerMu              sync.RWMutex
	windowsShellRunner       = defaultWindowsShellRunner
	windowsShellRunnerCustom = false
)

const swShowNormal = 1

// defaultWindowsShellRunner 采用纯 Go Win32 系统调用方式，基于 shell32.dll 的 ShellExecuteW 调起默认浏览器。
// 彻底避免 cmd /c start "" 引起的控制台黑框弹出与 URL 中 '&' 字符被 shell 截断解析的安全隐患。
func defaultWindowsShellRunner(rawURL string) error {
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return fmt.Errorf("utf16 verb: %w", err)
	}
	urlPtr, err := windows.UTF16PtrFromString(rawURL)
	if err != nil {
		return fmt.Errorf("utf16 url: %w", err)
	}

	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		0,
		uintptr(swShowNormal),
	)

	// Win32 规范中，返回值大于 32 即表示成功；若 <= 32 则将 HINSTANCE 错误码格式化返回。
	if ret <= 32 {
		return fmt.Errorf("%w with code %d", ErrShellExecute, ret)
	}
	return nil
}

// SetWindowsShellRunner 替换 Windows 平台下的 ShellExecute 执行器，主要用于单元测试。
// 返回恢复原执行器的函数。
func SetWindowsShellRunner(runner func(rawURL string) error) func() {
	winRunnerMu.Lock()
	prev := windowsShellRunner
	prevCustom := windowsShellRunnerCustom
	windowsShellRunner = runner
	windowsShellRunnerCustom = true
	winRunnerMu.Unlock()
	return func() {
		winRunnerMu.Lock()
		windowsShellRunner = prev
		windowsShellRunnerCustom = prevCustom
		winRunnerMu.Unlock()
	}
}

// ResetWindowsShellRunner 将 Windows 平台下的 ShellExecute 执行器重置为默认实现。
func ResetWindowsShellRunner() {
	winRunnerMu.Lock()
	windowsShellRunner = defaultWindowsShellRunner
	windowsShellRunnerCustom = false
	winRunnerMu.Unlock()
}

// runWindowsShell 获取当前的 ShellExecute 执行器并执行。
func runWindowsShell(rawURL string) error {
	winRunnerMu.RLock()
	isCustom := windowsShellRunnerCustom
	runner := windowsShellRunner
	winRunnerMu.RUnlock()

	if isCustom {
		return runner(rawURL)
	}

	if isCommandRunnerOverridden() {
		return runCommand("shell32.dll", "ShellExecuteW", rawURL)
	}

	return runner(rawURL)
}

// openBrowser 在 Windows 平台下调用 Win32 原生 ShellExecute 调起默认浏览器。
func openBrowser(rawURL string) error {
	return runWindowsShell(rawURL)
}
