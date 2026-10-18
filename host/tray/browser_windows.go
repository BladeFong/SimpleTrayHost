//go:build windows

package tray

// browserCommand 组装 Windows 下启动默认浏览器的命令及参数。
// 采用 cmd /c start "" <url>，前置空标题 "" 防范 URL 被 start 误识别为控制台窗口标题。
func browserCommand(rawURL string) (string, []string) {
	return "cmd", []string{"/c", "start", "", rawURL}
}

// openBrowser 在 Windows 平台下调用命令执行器调起默认浏览器。
func openBrowser(rawURL string) error {
	name, args := browserCommand(rawURL)
	return runCommand(name, args...)
}
