//go:build darwin

package notify

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
	"simple-tray-host/ipc"
)

const (
	// darwinNotificationTimeout 限制等待 UserNotifications 异步回调（授权请求/通知投递）的时长，
	// 避免权限弹窗无人响应或系统回调丢失时长时间阻塞通知派发协程。
	darwinNotificationTimeout = 5 * time.Second

	// unAuthorizationOptionAlert 对应 UNAuthorizationOptionAlert (1 << 2)，
	// 仅请求横幅/通知中心展示权限，不请求角标或提示音。
	unAuthorizationOptionAlert = 1 << 2
)

// DarwinNotifier 基于 macOS UserNotifications 框架发送原生通知，
// 并通过 UNNotificationAttachment 将 msg.Icon 指定的本地图标文件附加到通知中。
//
// 使用方需将宿主运行在带 CFBundleIdentifier 的 .app Bundle 内；未打包时 Show 返回错误，
// 不会触发 UNUserNotificationCenter 的 Objective-C 异常导致进程终止。
type DarwinNotifier struct{}

// NewDarwinNotifier 创建 DarwinNotifier 实例。
func NewDarwinNotifier() *DarwinNotifier {
	return &DarwinNotifier{}
}

// DefaultNotifier 返回 macOS 平台的默认 Notifier 实现。
func DefaultNotifier(aumid ...string) Notifier {
	return NewDarwinNotifier()
}

// Show 发送一条 macOS 原生通知。
// msg.Icon 非空时尝试作为通知附件展示，附件创建失败按 IPC 协议降级为无图标通知。
func (n *DarwinNotifier) Show(msg ipc.NotifyMsg) error {
	identifier := msg.ID
	if identifier == "" {
		identifier = fmt.Sprintf("simple-tray-host-%d-%d", time.Now().UnixNano(), darwinNotificationSeq.Add(1))
	}
	if err := showDarwinNotification(identifier, msg.Title, msg.Body, msg.Icon); err != nil {
		return fmt.Errorf("macOS notification failed: %w", err)
	}
	return nil
}

var darwinNotificationSeq atomic.Uint64

// userNotifications 缓存 UserNotifications 框架相关的类、selector 与回调函数指针。
type userNotifications struct {
	centerClass     uintptr
	contentClass    uintptr
	attachmentClass uintptr
	requestClass    uintptr

	selCurrentCenter   uintptr
	selRequestAuth     uintptr
	selAddNotification uintptr
	selSetTitle        uintptr
	selSetBody         uintptr
	selSetAttachments  uintptr
	selAttachment      uintptr
	selRequest         uintptr

	authInvoke uintptr
	addInvoke  uintptr
}

var (
	unOnce sync.Once
	unRT   userNotifications
	unErr  error
)

func loadUserNotifications() (*userNotifications, error) {
	unOnce.Do(func() {
		rt, err := loadObjcRuntime()
		if err != nil {
			unErr = err
			return
		}

		var u userNotifications
		classes := []struct {
			target *uintptr
			name   string
		}{
			{&u.centerClass, "UNUserNotificationCenter"},
			{&u.contentClass, "UNMutableNotificationContent"},
			{&u.attachmentClass, "UNNotificationAttachment"},
			{&u.requestClass, "UNNotificationRequest"},
		}
		for _, class := range classes {
			cls, err := rt.lookupClass(class.name)
			if err != nil {
				unErr = err
				return
			}
			*class.target = cls
		}

		selectors := []struct {
			target *uintptr
			name   string
		}{
			{&u.selCurrentCenter, "currentNotificationCenter"},
			{&u.selRequestAuth, "requestAuthorizationWithOptions:completionHandler:"},
			{&u.selAddNotification, "addNotificationRequest:withCompletionHandler:"},
			{&u.selSetTitle, "setTitle:"},
			{&u.selSetBody, "setBody:"},
			{&u.selSetAttachments, "setAttachments:"},
			{&u.selAttachment, "attachmentWithIdentifier:URL:options:error:"},
			{&u.selRequest, "requestWithIdentifier:content:trigger:"},
		}
		for _, sel := range selectors {
			selector, err := rt.lookupSelector(sel.name)
			if err != nil {
				unErr = err
				return
			}
			*sel.target = selector
		}

		u.authInvoke = ffi.NewCallback(onAuthorizationResult)
		u.addInvoke = ffi.NewCallback(onNotificationRequestCompleted)
		unRT = u
	})
	if unErr != nil {
		return nil, unErr
	}
	return &unRT, nil
}

type authorizationRequest struct {
	result chan authorizationResult
}

type authorizationResult struct {
	granted bool
	errText string
}

type notificationRequest struct {
	result chan string
}

func showDarwinNotification(identifier, title, body, iconPath string) error {
	// Go 协程可能在 OS 线程间迁移，而 NSAutoreleasePool 是线程局部的：
	// 锁定当前线程，确保整个 Show 期间创建的 autoreleased 对象都在同一线程上 drain。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	rt, err := loadObjcRuntime()
	if err != nil {
		return fmt.Errorf("initialize Objective-C runtime: %w", err)
	}

	pool, err := rt.newAutoreleasePool()
	if err != nil {
		return fmt.Errorf("create autorelease pool: %w", err)
	}
	defer pool.drain()

	un, err := loadUserNotifications()
	if err != nil {
		return fmt.Errorf("initialize UserNotifications: %w", err)
	}

	bundleID, err := rt.currentBundleIdentifier()
	if err != nil {
		return err
	}
	if bundleID == "" {
		return errors.New("macOS notifications require an .app bundle with a CFBundleIdentifier")
	}

	center, err := rt.sendIDs(un.centerClass, un.selCurrentCenter)
	if err != nil {
		return fmt.Errorf("get notification center: %w", err)
	}
	if center == 0 {
		return errors.New("notification center unavailable")
	}

	if err := un.requestAuthorization(rt, center); err != nil {
		return err
	}

	content, err := un.newContent(rt, title, body)
	if err != nil {
		return err
	}
	defer rt.releaseObject(content)

	if iconPath != "" {
		// icon 字段按 IPC 协议为尽力而为：附件创建或设置失败时降级为无图标通知，不阻断主通知投递。
		if err := un.attachIcon(rt, content, iconPath); err != nil {
			fmt.Fprintf(os.Stderr, "warning: macOS notification icon skipped: %v\n", err)
		}
	}

	request, err := un.newRequest(rt, identifier, content)
	if err != nil {
		return err
	}

	return un.addRequest(rt, center, request)
}

// requestAuthorization 在每次投递前确认授权状态：首次调用触发系统授权弹窗，
// 已决定时系统直接回传当前状态，可感知用户在系统设置中的权限变更。
func (u *userNotifications) requestAuthorization(rt *objcRuntime, center uintptr) error {
	completion := &authorizationRequest{result: make(chan authorizationResult, 1)}
	block, err := rt.newBlock(u.authInvoke, completion)
	if err != nil {
		return fmt.Errorf("create authorization completion block: %w", err)
	}

	argTypes := []*types.TypeDescriptor{types.UInt64TypeDescriptor, types.PointerTypeDescriptor}
	args := []uintptr{uintptr(unAuthorizationOptionAlert), block}
	if err := rt.sendMsg(center, u.selRequestAuth, types.VoidTypeDescriptor, argTypes, args, nil); err != nil {
		rt.abortBlock(block)
		return fmt.Errorf("request notification authorization: %w", err)
	}
	// 释放本侧持有的块引用；Objective-C 在投递前已复制该块，后续由系统持有引用。
	rt.releaseBlock(block)

	timer := time.NewTimer(darwinNotificationTimeout)
	defer timer.Stop()
	select {
	case result := <-completion.result:
		if result.errText != "" {
			return fmt.Errorf("notification authorization failed: %s", result.errText)
		}
		if !result.granted {
			return errors.New("notification permission was not granted")
		}
		return nil
	case <-timer.C:
		forgetObjcBlock(block)
		return errors.New("timed out waiting for notification authorization")
	}
}

func (u *userNotifications) newContent(rt *objcRuntime, title, body string) (uintptr, error) {
	allocObj, err := rt.sendIDs(u.contentClass, rt.selAlloc)
	if err != nil {
		return 0, fmt.Errorf("allocate notification content: %w", err)
	}
	if allocObj == 0 {
		return 0, errors.New("allocate notification content: returned nil")
	}
	content, err := rt.sendIDs(allocObj, rt.selInit)
	if err != nil {
		rt.releaseObject(allocObj)
		return 0, fmt.Errorf("initialize notification content: %w", err)
	}
	if content == 0 {
		rt.releaseObject(allocObj)
		return 0, errors.New("initialize notification content: returned nil")
	}

	titleObj, err := rt.newString(title)
	if err != nil {
		rt.releaseObject(content)
		return 0, fmt.Errorf("create notification title: %w", err)
	}
	if err := rt.sendVoidIDs(content, u.selSetTitle, titleObj); err != nil {
		rt.releaseObject(content)
		return 0, fmt.Errorf("set notification title: %w", err)
	}

	bodyObj, err := rt.newString(body)
	if err != nil {
		rt.releaseObject(content)
		return 0, fmt.Errorf("create notification body: %w", err)
	}
	if err := rt.sendVoidIDs(content, u.selSetBody, bodyObj); err != nil {
		rt.releaseObject(content)
		return 0, fmt.Errorf("set notification body: %w", err)
	}

	return content, nil
}

func (u *userNotifications) attachIcon(rt *objcRuntime, content uintptr, iconPath string) error {
	pathObj, err := rt.newString(iconPath)
	if err != nil {
		return fmt.Errorf("create icon path: %w", err)
	}
	fileURL, err := rt.sendIDs(rt.clsNSURL, rt.selFileURLWithPath, pathObj)
	if err != nil {
		return fmt.Errorf("create icon file URL: %w", err)
	}
	if fileURL == 0 {
		return fmt.Errorf("create icon file URL for %q: returned nil", iconPath)
	}

	attachmentID, err := rt.newString("icon")
	if err != nil {
		return fmt.Errorf("create attachment identifier: %w", err)
	}

	var errObj uintptr
	var pinner runtime.Pinner
	pinner.Pin(&errObj)
	attachment, err := rt.sendIDs(u.attachmentClass, u.selAttachment,
		attachmentID, fileURL, 0, uintptr(unsafe.Pointer(&errObj)))
	pinner.Unpin()
	if err != nil {
		return fmt.Errorf("create notification attachment: %w", err)
	}
	if attachment == 0 {
		if errObj != 0 {
			return fmt.Errorf("create notification attachment for %q: %s", iconPath, rt.nsErrorDescription(errObj))
		}
		return fmt.Errorf("create notification attachment for %q: unknown error", iconPath)
	}

	attachments, err := rt.sendIDs(rt.clsNSArray, rt.selArrayWithObject, attachment)
	if err != nil {
		return fmt.Errorf("wrap notification attachment: %w", err)
	}
	if attachments == 0 {
		return errors.New("wrap notification attachment: returned nil")
	}
	if err := rt.sendVoidIDs(content, u.selSetAttachments, attachments); err != nil {
		return fmt.Errorf("set notification attachments: %w", err)
	}
	return nil
}

func (u *userNotifications) newRequest(rt *objcRuntime, identifier string, content uintptr) (uintptr, error) {
	idObj, err := rt.newString(identifier)
	if err != nil {
		return 0, fmt.Errorf("create notification identifier: %w", err)
	}
	request, err := rt.sendIDs(u.requestClass, u.selRequest, idObj, content, 0)
	if err != nil {
		return 0, fmt.Errorf("create notification request: %w", err)
	}
	if request == 0 {
		return 0, errors.New("create notification request: returned nil")
	}
	return request, nil
}

func (u *userNotifications) addRequest(rt *objcRuntime, center, request uintptr) error {
	completion := &notificationRequest{result: make(chan string, 1)}
	block, err := rt.newBlock(u.addInvoke, completion)
	if err != nil {
		return fmt.Errorf("create notification completion block: %w", err)
	}
	if err := rt.sendVoidIDs(center, u.selAddNotification, request, block); err != nil {
		rt.abortBlock(block)
		return fmt.Errorf("add notification request: %w", err)
	}
	// 释放本侧持有的块引用；Objective-C 在投递前已复制该块，后续由系统持有引用。
	rt.releaseBlock(block)

	timer := time.NewTimer(darwinNotificationTimeout)
	defer timer.Stop()
	select {
	case errText := <-completion.result:
		if errText != "" {
			return fmt.Errorf("notification request rejected: %s", errText)
		}
		return nil
	case <-timer.C:
		forgetObjcBlock(block)
		return errors.New("timed out waiting for notification delivery")
	}
}

func onAuthorizationResult(block uintptr, granted int8, errObj uintptr) {
	result := authorizationResult{granted: granted != 0}
	if errObj != 0 {
		result.errText = objcErrorDescription(errObj)
	}
	if ctx, ok := takeObjcBlockContext(block); ok {
		if request, ok := ctx.(*authorizationRequest); ok {
			select {
			case request.result <- result:
			default:
			}
		}
	}
}

func onNotificationRequestCompleted(block uintptr, errObj uintptr) {
	errText := ""
	if errObj != 0 {
		errText = objcErrorDescription(errObj)
	}
	if ctx, ok := takeObjcBlockContext(block); ok {
		if request, ok := ctx.(*notificationRequest); ok {
			select {
			case request.result <- errText:
			default:
			}
		}
	}
}

func objcErrorDescription(errObj uintptr) string {
	rt, err := loadObjcRuntime()
	if err != nil {
		return "unknown error"
	}
	return rt.nsErrorDescription(errObj)
}
