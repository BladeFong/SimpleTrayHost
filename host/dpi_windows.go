//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32DPI  = windows.NewLazySystemDLL("user32.dll")
	shcoreDPI  = windows.NewLazySystemDLL("shcore.dll")
	shell32DPI = windows.NewLazySystemDLL("shell32.dll")

	procSetProcessDpiAwarenessContext          = user32DPI.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDpiAwareness                 = shcoreDPI.NewProc("SetProcessDpiAwareness")
	procSetProcessDPIAware                    = user32DPI.NewProc("SetProcessDPIAware")
	procSetCurrentProcessExplicitAppUserModelID = shell32DPI.NewProc("SetCurrentProcessExplicitAppUserModelID")
)

func init() {
	// 1. 注册进程级 AppUserModelID (AUMID)
	// 告知 Windows 10/11 系统的通知管理服务本应用的身份标识。
	// 这确保发送的所有系统通知在桌面横幅退场后，均能完整归档并常驻在 Windows 11 通知中心（Win + N）中。
	if procSetCurrentProcessExplicitAppUserModelID.Find() == nil {
		appID, err := windows.UTF16PtrFromString("SimpleTrayHost")
		if err == nil {
			_, _, _ = procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(appID)))
		}
	}

	// 2. 声明每显示器独立 DPI 感知 (PerMonitorV2)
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
