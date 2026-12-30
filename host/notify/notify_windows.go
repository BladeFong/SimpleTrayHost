//go:build windows

package notify

import (
	"fmt"
	"hash/fnv"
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
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procFindWindowExW            = user32.NewProc("FindWindowExW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")

	procShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")

	gdiplus                         = windows.NewLazySystemDLL("gdiplus.dll")
	procGdiplusStartup              = gdiplus.NewProc("GdiplusStartup")
	procGdiplusShutdown             = gdiplus.NewProc("GdiplusShutdown")
	procGdipCreateBitmapFromFile    = gdiplus.NewProc("GdipCreateBitmapFromFile")
	procGdipCreateBitmapFromScan0   = gdiplus.NewProc("GdipCreateBitmapFromScan0")
	procGdipGetImageGraphicsContext = gdiplus.NewProc("GdipGetImageGraphicsContext")
	procGdipSetInterpolationMode    = gdiplus.NewProc("GdipSetInterpolationMode")
	procGdipSetPixelOffsetMode      = gdiplus.NewProc("GdipSetPixelOffsetMode")
	procGdipSetCompositingQuality   = gdiplus.NewProc("GdipSetCompositingQuality")
	procGdipSetSmoothingMode        = gdiplus.NewProc("GdipSetSmoothingMode")
	procGdipDrawImageRectI          = gdiplus.NewProc("GdipDrawImageRectI")
	procGdipDeleteGraphics          = gdiplus.NewProc("GdipDeleteGraphics")
	procGdipDisposeImage            = gdiplus.NewProc("GdipDisposeImage")
	procGdipCreateHICONFromBitmap   = gdiplus.NewProc("GdipCreateHICONFromBitmap")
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
	icons       balloonIconCache
}

// NewWindowsNotifier 创建 WindowsNotifier 实例。
func NewWindowsNotifier() *WindowsNotifier {
	return &WindowsNotifier{
		uid: 1001,
	}
}

// DefaultNotifier 返回 Windows 平台的默认 Notifier 实现。
// 传入非空 AUMID 时使用 WinRT ToastNotificationManager，失败回退经典通知路径；
// 未传入时保持经典 Shell_NotifyIconW 行为。
func DefaultNotifier(aumid ...string) Notifier {
	if len(aumid) > 0 && strings.TrimSpace(aumid[0]) != "" {
		return NewWindowsToastNotifier(aumid[0], NewWindowsNotifier())
	}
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
// gogpu/systray v0.4+ 通过 FNV-32a(externalID) | 0x80000000 计算确定性 uID；
// 优先验证已注册的外部标识，再回退 1..maxNotifyIconUIDProbe 探测（兼容旧版自增 uID）。
func probeNotifyIconUID(hwnd uintptr) uint32 {
	check := func(uid uint32) bool {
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
		return int32(r1) >= 0
	}

	if extID := GetTrayExternalID(); extID != "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(extID))
		if uid := h.Sum32() | 0x80000000; check(uid) {
			return uid
		}
	}
	for uid := uint32(1); uid <= maxNotifyIconUIDProbe; uid++ {
		if check(uid) {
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

type cachedBalloonIcon struct {
	hicon   uintptr
	modTime time.Time
	size    int64
}

// balloonIconCache 按图标文件路径缓存 HICON，在进程生命周期内复用：
//   - 直到同一路径文件内容（size/mtime）变化前，后续通知共享同一个 HICON；
//   - 文件变化时创建新 HICON，旧句柄保留到 Close（可能仍被已展示通知引用）；
//   - 所有句柄在 Close() 时统一 DestroyIcon，进程退出时由系统兜底回收。
type balloonIconCache struct {
	mu      sync.Mutex
	entries map[string]cachedBalloonIcon
	retired []uintptr
}

func (c *balloonIconCache) get(path string) (uintptr, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("stat icon %q: %w", path, err)
	}
	if info.IsDir() {
		return 0, fmt.Errorf("icon path %q is a directory", path)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, ok := c.entries[path]; ok &&
		entry.size == info.Size() && entry.modTime.Equal(info.ModTime()) {
		return entry.hicon, nil
	}

	hicon, err := createHICONFromPNGFile(path)
	if err != nil {
		return 0, err
	}
	if c.entries == nil {
		c.entries = make(map[string]cachedBalloonIcon)
	}
	if old, ok := c.entries[path]; ok && old.hicon != 0 {
		c.retired = append(c.retired, old.hicon)
	}
	c.entries[path] = cachedBalloonIcon{
		hicon:   hicon,
		modTime: info.ModTime(),
		size:    info.Size(),
	}
	return hicon, nil
}

func (c *balloonIconCache) close() {
	c.mu.Lock()
	handles := make([]uintptr, 0, len(c.entries)+len(c.retired))
	for _, entry := range c.entries {
		if entry.hicon != 0 {
			handles = append(handles, entry.hicon)
		}
	}
	handles = append(handles, c.retired...)
	c.entries = nil
	c.retired = nil
	c.mu.Unlock()

	for _, hicon := range handles {
		procDestroyIcon.Call(hicon)
	}
}

func showOnTrayWindow(hwnd uintptr, uid uint32, msg ipc.NotifyMsg, icons *balloonIconCache) error {
	nid := notifyIconData{
		cbSize:            uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:              hwnd,
		uID:               uid,
		uFlags:            nifInfo,
		uTimeoutOrVersion: 5000,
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
		if hicon, err := icons.get(msg.Icon); err == nil && hicon != 0 {
			hballoon = hicon
			nid.hBalloonIcon = hicon
		}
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
	hwnd, uid := findSystrayWindow()
	if hwnd != 0 {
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
		cbSize:            uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:              n.hwnd,
		uID:               n.uid,
		uFlags:            nifInfo,
		uTimeoutOrVersion: 5000,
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
		if hicon, err := n.icons.get(msg.Icon); err == nil && hicon != 0 {
			hballoon = hicon
			nid.hBalloonIcon = hicon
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
		return fmt.Errorf("Shell_NotifyIconW failed")
	}
	n.iconCreated = true
	return nil
}

// Close 释放 WindowsNotifier 占用的 Win32 消息窗口与缓存的通知图标句柄。
func (n *WindowsNotifier) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.hwnd == 0 {
		// 托盘窗口挂接路径不持有独立窗口，仍需回收缓存的通知图标句柄。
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

// GDI+ Flat API 启动结构与常量（与 gdiplusflat.h 对应）。
type gdiplusStartupInput struct {
	gdiplusVersion           uint32
	debugEventCallback       uintptr
	suppressBackgroundThread int32
	suppressExternalCodecs   int32
}

type gdiplusStartupOutput struct {
	notificationHook   uintptr
	notificationUnhook uintptr
}

const (
	gdiplusPixelFormat32bppARGB = 0x0026200A

	gdiplusInterpolationModeHighQualityBicubic = 7
	gdiplusPixelOffsetModeHighQuality          = 2
	gdiplusCompositingQualityHighQuality       = 2
	gdiplusSmoothingModeHighQuality            = 2
)

func gdiplusStatus(r1 uintptr) int32 {
	return int32(uint32(r1))
}

// createHICONFromPNGFile 使用 GDI+ 从 PNG 文件加载并按 256×256 生成 HICON，
// 调用链与 参考实现保持一致（GdipCreateBitmapFromFile → 缩放 → GdipCreateHICONFromBitmap）。
func createHICONFromPNGFile(path string) (uintptr, error) {
	pathUTF16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("invalid icon path: %w", err)
	}

	var token uintptr
	startupInput := gdiplusStartupInput{gdiplusVersion: 1}
	var startupOutput gdiplusStartupOutput
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdiplusStartup.Call(
			uintptr(unsafe.Pointer(&token)),
			uintptr(unsafe.Pointer(&startupInput)),
			uintptr(unsafe.Pointer(&startupOutput)),
		)
		return r1
	}()); status != 0 {
		return 0, fmt.Errorf("GdiplusStartup failed: status=%d", status)
	}
	defer procGdiplusShutdown.Call(token)

	var srcBitmap uintptr
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdipCreateBitmapFromFile.Call(
			uintptr(unsafe.Pointer(pathUTF16)),
			uintptr(unsafe.Pointer(&srcBitmap)),
		)
		return r1
	}()); status != 0 || srcBitmap == 0 {
		return 0, fmt.Errorf("GdipCreateBitmapFromFile failed: status=%d", status)
	}
	defer procGdipDisposeImage.Call(srcBitmap)

	var dstBitmap uintptr
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdipCreateBitmapFromScan0.Call(
			balloonIconSize,
			balloonIconSize,
			balloonIconSize*4,
			gdiplusPixelFormat32bppARGB,
			0,
			uintptr(unsafe.Pointer(&dstBitmap)),
		)
		return r1
	}()); status != 0 || dstBitmap == 0 {
		return 0, fmt.Errorf("GdipCreateBitmapFromScan0(target) failed: status=%d", status)
	}
	defer procGdipDisposeImage.Call(dstBitmap)

	var graphics uintptr
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdipGetImageGraphicsContext.Call(
			dstBitmap,
			uintptr(unsafe.Pointer(&graphics)),
		)
		return r1
	}()); status != 0 || graphics == 0 {
		return 0, fmt.Errorf("GdipGetImageGraphicsContext failed: status=%d", status)
	}
	defer procGdipDeleteGraphics.Call(graphics)

	procGdipSetInterpolationMode.Call(graphics, gdiplusInterpolationModeHighQualityBicubic)
	procGdipSetPixelOffsetMode.Call(graphics, gdiplusPixelOffsetModeHighQuality)
	procGdipSetCompositingQuality.Call(graphics, gdiplusCompositingQualityHighQuality)
	procGdipSetSmoothingMode.Call(graphics, gdiplusSmoothingModeHighQuality)
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdipDrawImageRectI.Call(
			graphics,
			srcBitmap,
			0,
			0,
			balloonIconSize,
			balloonIconSize,
		)
		return r1
	}()); status != 0 {
		return 0, fmt.Errorf("GdipDrawImageRectI failed: status=%d", status)
	}

	var hicon uintptr
	if status := gdiplusStatus(func() uintptr {
		r1, _, _ := procGdipCreateHICONFromBitmap.Call(
			dstBitmap,
			uintptr(unsafe.Pointer(&hicon)),
		)
		return r1
	}()); status != 0 || hicon == 0 {
		return 0, fmt.Errorf("GdipCreateHICONFromBitmap failed: status=%d", status)
	}
	return hicon, nil
}
