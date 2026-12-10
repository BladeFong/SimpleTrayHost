//go:build !windows

package tray

import "runtime"

// browserCommand 组装非 Windows 平台（Linux / macOS 等）下启动默认浏览器的命令及参数。
// macOS 下使用 open <url>，Linux 等类 Unix 平台下使用 xdg-open <url>。
func browserCommand(rawURL string) (string, []string) {
	if runtime.GOOS == "darwin" {
		return "open", []string{rawURL}
	}
	return "xdg-open", []string{rawURL}
}

// openBrowser 在非 Windows 平台下调用命令执行器调起默认浏览器。
func openBrowser(rawURL string) error {
	name, args := browserCommand(rawURL)
	return runCommand(name, args...)
}
