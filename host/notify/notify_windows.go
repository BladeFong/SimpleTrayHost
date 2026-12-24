//go:build windows

package notify

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"strings"
	"sync"
	"time"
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

	// balloonIconSize 是气泡通知 HICON 的期望边长。在 PerMonitorV2 DPI 感知与
	// 200% 缩放下，32×32 HICON 会使 Shell_NotifyIconW(NIM_MODIFY) 失败并回退到
	// 系统默认图标；256×256 可被接受且在高分屏下清晰。
	balloonIconSize = 256

	// balloonIconReleaseGrace 是在通知超时之外额外保留 HICON 的宽限时间，
	// 覆盖系统通知退场动画，避免 toast 尚未完全消失时图标句柄已被销毁。
	balloonIconReleaseGrace = time.Second

	// balloonIconMinKeepAlive 是 timeout > 0 时 HICON 的最小保活时长。
	// Windows 忽略 uTimeoutOrVersion，toast 实际展示时长由系统控制，
	// 短 timeout 仍须保证图标在系统展示期间存活。
	balloonIconMinKeepAlive = 30 * time.Second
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
	icons       balloonIconTracker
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

// balloonIconKey 标识承载气泡通知的托盘图标目标。
type balloonIconKey struct {
	hwnd uintptr
	uid  uint32
}

type balloonIconLease struct {
	hicon uintptr
	timer *time.Timer
}

// balloonIconReleaseDelay 返回通知结束后延迟释放 HICON 的时长。
// 返回 0 表示常驻通知（timeout=0），不自动释放，保留到被同一目标的新通知取代或 Close。
// timeout > 0 时至少保活 balloonIconMinKeepAlive，因为 Windows 忽略 uTimeoutOrVersion，
// 实际展示时长由系统控制，不能仅按 msg.Timeout 提前释放。
func balloonIconReleaseDelay(timeout *int) time.Duration {
	timeoutMs := DefaultTimeoutMs
	if timeout != nil {
		timeoutMs = *timeout
	}
	if timeoutMs <= 0 {
		// 协议入口已拒绝负数；直接调用时按常驻处理，宁可延后释放也不提前销毁。
		return 0
	}
	delay := time.Duration(timeoutMs)*time.Millisecond + balloonIconReleaseGrace
	return max(delay, balloonIconMinKeepAlive)
}

// balloonIconTracker 跟踪已发出的气泡通知 HICON 句柄，确保 toast 展示期间句柄存活：
//   - timeout > 0：在 timeout + balloonIconReleaseGrace 后销毁，且不少于 balloonIconMinKeepAlive；
//   - timeout == 0：常驻通知，不设自动释放，保留到同一托盘目标收到新通知或 Close；
//   - 同一托盘目标收到新通知时，旧句柄立即销毁（旧气泡已被新气泡取代）；
//   - Close 时停止全部定时器并销毁剩余句柄，避免常驻/长超时通知长期占用句柄。
type balloonIconTracker struct {
	mu     sync.Mutex
	leases map[balloonIconKey]balloonIconLease
}

// replace 登记本次成功通知的 HICON 并安排延迟释放，同时释放同一目标上被取代的旧句柄。
// hicon 为 0 表示本次通知无自定义图标，仅释放旧句柄。
func (t *balloonIconTracker) replace(key balloonIconKey, hicon uintptr, timeout *int) {
	delay := balloonIconReleaseDelay(timeout)

	t.mu.Lock()
	if t.leases == nil {
		t.leases = make(map[balloonIconKey]balloonIconLease)
	}
	old, hasOld := t.leases[key]
	if hasOld {
		delete(t.leases, key)
		if old.timer != nil {
			old.timer.Stop()
		}
	}
	if hicon != 0 {
		lease := balloonIconLease{hicon: hicon}
		if delay > 0 {
			lease.timer = time.AfterFunc(delay, func() {
				t.releaseExpired(key, hicon)
			})
		}
		t.leases[key] = lease
	}
	t.mu.Unlock()

	if hasOld && old.hicon != 0 {
		procDestroyIcon.Call(old.hicon)
	}
}

// releaseExpired 在延迟定时器到期时销毁对应句柄；若句柄已被新通知取代或 Close 回收则跳过。
func (t *balloonIconTracker) releaseExpired(key balloonIconKey, hicon uintptr) {
	t.mu.Lock()
	lease, ok := t.leases[key]
	if !ok || lease.hicon != hicon {
		t.mu.Unlock()
		return
	}
	delete(t.leases, key)
	t.mu.Unlock()

	procDestroyIcon.Call(hicon)
}

// close 停止全部延迟释放定时器并销毁尚未释放的图标句柄。
func (t *balloonIconTracker) close() {
	t.mu.Lock()
	leases := t.leases
	t.leases = nil
	t.mu.Unlock()

	for _, lease := range leases {
		if lease.timer != nil {
			lease.timer.Stop()
		}
		if lease.hicon != 0 {
			procDestroyIcon.Call(lease.hicon)
		}
	}
}

func showOnTrayWindow(hwnd uintptr, uid uint32, msg ipc.NotifyMsg, icons *balloonIconTracker) error {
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
	nid.dwInfoFlags = notificationInfoFlags(msg.Urgency, hballoon != 0)

	ret, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ret == 0 {
		if hballoon != 0 {
			procDestroyIcon.Call(hballoon)
		}
		return fmt.Errorf("Shell_NotifyIconW NIM_MODIFY on tray window failed")
	}
	icons.replace(balloonIconKey{hwnd: hwnd, uid: uid}, hballoon, msg.Timeout)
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
		if err := showOnTrayWindow(hwnd, uid, msg, &n.icons); err == nil {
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
	if ret == 0 {
		if hballoon != 0 {
			procDestroyIcon.Call(hballoon)
		}
		return fmt.Errorf("Shell_NotifyIconW failed")
	}
	n.iconCreated = true
	n.icons.replace(balloonIconKey{hwnd: n.hwnd, uid: n.uid}, hballoon, msg.Timeout)

	return nil
}

// Close 释放 WindowsNotifier 占用的 Win32 消息窗口与通知图标句柄。
func (n *WindowsNotifier) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.hwnd == 0 {
		// 托盘窗口挂接路径不持有独立窗口，仍需回收其延迟释放的图标句柄。
		n.icons.close()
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
	n.icons.close()
	return nil
}

func createHICONFromPNG(data []byte) (uintptr, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("empty icon data")
	}
	ret, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		1,               // fIcon = TRUE
		0x00030000,      // dwVer = 0x00030000
		balloonIconSize, // cxDesired
		balloonIconSize, // cyDesired
		0,               // lrDefaultColor
	)
	if ret == 0 {
		return 0, fmt.Errorf("CreateIconFromResourceEx failed")
	}
	return ret, nil
}
