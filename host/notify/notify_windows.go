//go:build windows

package notify

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"simple-tray-host/ipc"
)

const (
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifNone      = 0x00000000
	niifInfo      = 0x00000001
	niifWarning   = 0x00000002
	niifError     = 0x00000003
	niifUser      = 0x00000004
	niifLargeIcon = 0x00000020

	hwndMessage = ^uintptr(2) // (HWND)-3 = HWND_MESSAGE

	// maxNotifyIconUIDProbe 限制 Shell_NotifyIconGetRect 探测 uID 的上限，
	// 正常情况下托盘图标的 uID 很小（如 2），避免异常环境下无界循环。
	maxNotifyIconUIDProbe = 1024
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procFindWindowExW            = user32.NewProc("FindWindowExW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")

	procShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
)

type notifyIconData struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

// notifyIconIdentifier 对应 Win32 NOTIFYICONIDENTIFIER，用于 Shell_NotifyIconGetRect 查询图标。
type notifyIconIdentifier struct {
	cbSize   uint32
	hWnd     uintptr
	uID      uint32
	guidItem [16]byte
}

type winRect struct {
	left, top, right, bottom int32
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

// WindowsNotifier 基于 Win32 Shell_NotifyIconW 实现 Windows 平台的系统通知。
type WindowsNotifier struct {
	mu          sync.Mutex
	hwnd        uintptr
	uid         uint32
	iconCreated bool
}

// NewWindowsNotifier 创建 WindowsNotifier 实例。
func NewWindowsNotifier() *WindowsNotifier {
	return &WindowsNotifier{
		uid: 1001,
	}
}

// DefaultNotifier 返回 Windows 平台的默认 Notifier 实现。
func DefaultNotifier() Notifier {
	return NewWindowsNotifier()
}

var (
	winClassOnce sync.Once
	winClassErr  error
)

func registerNotificationWindowClass() error {
	className, err := windows.UTF16PtrFromString("SimpleTrayHostNotificationMsg")
	if err != nil {
		return err
	}
	hinstance, _, _ := procGetModuleHandleW.Call(0)
	_ = procDefWindowProcW.Find()
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   procDefWindowProcW.Addr(),
		hInstance:     hinstance,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	return nil
}

func (n *WindowsNotifier) ensureWindow() error {
	if n.hwnd != 0 {
		return nil
	}
	winClassOnce.Do(func() {
		winClassErr = registerNotificationWindowClass()
	})
	if winClassErr != nil {
		return winClassErr
	}

	className, err := windows.UTF16PtrFromString("SimpleTrayHostNotificationMsg")
	if err != nil {
		return err
	}
	hinstance, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		0,
		0, 0, 0, 0,
		hwndMessage,
		0,
		hinstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed")
	}
	n.hwnd = hwnd

	// 通过 NIM_ADD 登记通知图标句柄
	nid := notifyIconData{
		cbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:   n.hwnd,
		uID:    n.uid,
		uFlags: nifMessage,
	}
	ret, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ret != 0 {
		n.iconCreated = true
	}
	return nil
}

func findSystrayWindow() (uintptr, uint32) {
	className, err := windows.UTF16PtrFromString("GoGPUSystrayMsg")
	if err != nil {
		return 0, 0
	}
	currentPID := windows.GetCurrentProcessId()
	var childHwnd uintptr
	for {
		childHwnd, _, _ = procFindWindowExW.Call(
			hwndMessage,
			childHwnd,
			uintptr(unsafe.Pointer(className)),
			0,
		)
		if childHwnd == 0 {
			break
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(childHwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == currentPID {
			if uid := probeNotifyIconUID(childHwnd); uid != 0 {
				return childHwnd, uid
			}
		}
	}
	return 0, 0
}

// probeNotifyIconUID 使用 Shell_NotifyIconGetRect 探测窗口实际注册的托盘图标 uID。
// gogpu/systray 的 TrayID 与 Win32 uID 各自自增（当前版本分别为 1 与 2），不可硬编码。
func probeNotifyIconUID(hwnd uintptr) uint32 {
	for uid := uint32(1); uid <= maxNotifyIconUIDProbe; uid++ {
		ident := notifyIconIdentifier{
			cbSize: uint32(unsafe.Sizeof(notifyIconIdentifier{})),
			hWnd:   hwnd,
			uID:    uid,
		}
		var rect winRect
		r1, _, _ := procShellNotifyIconGetRect.Call(
			uintptr(unsafe.Pointer(&ident)),
			uintptr(unsafe.Pointer(&rect)),
		)
		// HRESULT: >= 0 表示成功（SUCCEEDED）。
		if int32(r1) >= 0 {
			return uid
		}
	}
	return 0
}

// notificationInfoFlags 选择通知图标标志：有自定义 HICON 时使用标准
// NIIF_USER | NIIF_LARGE_ICON；否则按 urgency 选择系统信息/错误图标。
func notificationInfoFlags(urgency string, hasCustomIcon bool) uint32 {
	if hasCustomIcon {
		return niifUser | niifLargeIcon
	}
	if strings.ToLower(urgency) == "critical" {
		return niifError
	}
	return niifInfo
}

func showOnTrayWindow(hwnd uintptr, uid uint32, msg ipc.NotifyMsg) error {
	nid := notifyIconData{
		cbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:   hwnd,
		uID:    uid,
		uFlags: nifInfo,
	}

	if msg.Title != "" {
		titleUTF16, err := windows.UTF16FromString(msg.Title)
		if err == nil {
			maxLen := len(nid.szInfoTitle) - 1
			if len(titleUTF16) > maxLen {
				titleUTF16 = titleUTF16[:maxLen]
			}
			copy(nid.szInfoTitle[:], titleUTF16)
		}
	}

	if msg.Body != "" {
		bodyUTF16, err := windows.UTF16FromString(msg.Body)
		if err == nil {
			maxLen := len(nid.szInfo) - 1
			if len(bodyUTF16) > maxLen {
				bodyUTF16 = bodyUTF16[:maxLen]
			}
			copy(nid.szInfo[:], bodyUTF16)
		}
	}

	var hballoon uintptr
	if msg.Icon != "" {
		if data, err := os.ReadFile(msg.Icon); err == nil {
			if _, err := png.Decode(bytes.NewReader(data)); err == nil {
				if hicon, err := createHICONFromPNG(data); err == nil && hicon != 0 {
					hballoon = hicon
					nid.hBalloonIcon = hicon
				}
			}
		}
	}
	if hballoon != 0 {
		defer procDestroyIcon.Call(hballoon)
	}
	nid.dwInfoFlags = notificationInfoFlags(msg.Urgency, hballoon != 0)

	ret, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW NIM_MODIFY on tray window failed")
	}
	return nil
}

// Show 发射 Windows 原生气泡/Toast 通知。
func (n *WindowsNotifier) Show(msg ipc.NotifyMsg) error {
	// 1. 优先尝试直接挂接活跃的系统托盘窗口 (GoGPUSystrayMsg)，复用既有图标向 Explorer 发送 NIM_MODIFY。
	// 这确保：
	// a) 严格遵照 msg.Urgency 设置 dwInfoFlags (critical -> niifError, normal -> niifInfo)；
	// b) 触发系统级醒目警报音效与错误/通知角标；
	// c) 绝不创建幽灵托盘占位或导致托盘图标被覆盖隐藏。
	if hwnd, uid := findSystrayWindow(); hwnd != 0 {
		if err := showOnTrayWindow(hwnd, uid, msg); err == nil {
			return nil
		}
	}

	// 2. 若直接挂接失败，降级调用已注册的外部托盘处理器。
	if handler := GetTrayHandler(); handler != nil {
		return handler(msg)
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if err := n.ensureWindow(); err != nil {
		return err
	}

	nid := notifyIconData{
		cbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:   n.hwnd,
		uID:    n.uid,
		uFlags: nifInfo,
	}

	if msg.Title != "" {
		titleUTF16, err := windows.UTF16FromString(msg.Title)
		if err == nil {
			maxLen := len(nid.szInfoTitle) - 1
			if len(titleUTF16) > maxLen {
				titleUTF16 = titleUTF16[:maxLen]
			}
			copy(nid.szInfoTitle[:], titleUTF16)
		}
	}

	if msg.Body != "" {
		bodyUTF16, err := windows.UTF16FromString(msg.Body)
		if err == nil {
			maxLen := len(nid.szInfo) - 1
			if len(bodyUTF16) > maxLen {
				bodyUTF16 = bodyUTF16[:maxLen]
			}
			copy(nid.szInfo[:], bodyUTF16)
		}
	}

	var hballoon uintptr
	if msg.Icon != "" {
		if data, err := os.ReadFile(msg.Icon); err == nil {
			if _, err := png.Decode(bytes.NewReader(data)); err == nil {
				if hicon, err := createHICONFromPNG(data); err == nil && hicon != 0 {
					hballoon = hicon
					nid.hBalloonIcon = hicon
				}
			}
		}
	}
	if hballoon != 0 {
		defer procDestroyIcon.Call(hballoon)
	}
	nid.dwInfoFlags = notificationInfoFlags(msg.Urgency, hballoon != 0)

	action := uintptr(nimModify)
	if !n.iconCreated {
		action = uintptr(nimAdd)
	}

	ret, _, _ := procShellNotifyIconW.Call(action, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		if action == nimModify {
			action = nimAdd
			ret, _, _ = procShellNotifyIconW.Call(action, uintptr(unsafe.Pointer(&nid)))
		}
	}
	if ret != 0 {
		n.iconCreated = true
	} else {
		return fmt.Errorf("Shell_NotifyIconW failed")
	}

	return nil
}

// Close 释放 WindowsNotifier 占用的 Win32 消息窗口与通知图标句柄。
func (n *WindowsNotifier) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.hwnd == 0 {
		return nil
	}

	if n.iconCreated {
		nid := notifyIconData{
			cbSize: uint32(unsafe.Sizeof(notifyIconData{})),
			hWnd:   n.hwnd,
			uID:    n.uid,
		}
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		n.iconCreated = false
	}

	_, _, _ = procDestroyWindow.Call(n.hwnd)
	n.hwnd = 0
	return nil
}

func createHICONFromPNG(data []byte) (uintptr, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("empty icon data")
	}
	ret, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer = 0x00030000
		32,         // cxDesired
		32,         // cyDesired
		0,          // lrDefaultColor
	)
	if ret == 0 {
		return 0, fmt.Errorf("CreateIconFromResourceEx failed")
	}
	return ret, nil
}
