//go:build windows

package main

import "golang.org/x/sys/windows"

var (
	user32DPI = windows.NewLazySystemDLL("user32.dll")
	shcoreDPI = windows.NewLazySystemDLL("shcore.dll")

	procSetProcessDpiAwarenessContext = user32DPI.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDpiAwareness        = shcoreDPI.NewProc("SetProcessDpiAwareness")
	procSetProcessDPIAware            = user32DPI.NewProc("SetProcessDPIAware")
)

func init() {
	// 不调用 SetCurrentProcessExplicitAppUserModelID：当前为免安装、无 AUMID 注册信息的便携宿主，
	// 声明未注册的 AUMID 会让 Windows 11 通知左上角应用身份图标槽位留空；保持默认进程身份时，
	// Shell_NotifyIconW 气泡通知的 hBalloonIcon 可正常显示为通知图标。

	// 声明每显示器独立 DPI 感知 (PerMonitorV2)
	// 阻止 Windows 在高分屏笔记本（125%、150%、200% 缩放）上对托盘菜单进行低分辨率位图插值放大，
	// 让 Windows 11 直接以 1:1 原生物理矢量像素绘制菜单文字，呈现极度锐利细腻的高清字体。
	if procSetProcessDpiAwarenessContext.Find() == nil {
		ret, _, _ := procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // (uintptr)(-4) = DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
		if ret != 0 {
			return
		}
	}
	if procSetProcessDpiAwareness.Find() == nil {
		ret, _, _ := procSetProcessDpiAwareness.Call(2) // PROCESS_PER_MONITOR_DPI_AWARE
		if ret == 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}
