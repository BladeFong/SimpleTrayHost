//go:build windows

package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
	"simple-tray-host/ipc"
)

const (
	toastHResultSFalse         = 1
	toastHResultRPCChangedMode = 0x80010106
	// 平台对恰好 64 个 UTF-16 码元的 Tag 读取存在异常（put 成功、get 返回 E_INVALIDARG），
	// 预留 1 个码元，保证归一化结果始终可被稳定读回。
	toastTagMaxUTF16 = 63
)

var (
	combase                 = windows.NewLazySystemDLL("combase.dll")
	procWindowsCreateString = combase.NewProc("WindowsCreateString")
	procRoUninitialize      = combase.NewProc("RoUninitialize")
	toastTagSeq             uint64
)

// WindowsToastNotifier 使用 WinRT ToastNotificationManager 发送 Windows Toast。
// 仅当集成方通过 --aumid 显式传入已注册的 AppUserModelID 时启用；
// 任一 WinRT 步骤失败都回退到经典 Shell_NotifyIconW 通知路径。
type WindowsToastNotifier struct {
	mu       sync.RWMutex
	aumid    string
	group    string
	fallback Notifier
	show     func(aumid, xml, tag, group string, expireAt *time.Time) error
}

// SetAppName 设置 WinRT Toast 的 group（经 63 个 UTF-16 码元安全归一化）；
// 空串或全空白时回退 DefaultAppName。
func (n *WindowsToastNotifier) SetAppName(name string) {
	if n == nil {
		return
	}
	trimmed := strings.TrimSpace(name)
	var group string
	if trimmed != "" {
		group = normalizeToastTag(trimmed)
	}
	n.mu.Lock()
	n.group = group
	n.mu.Unlock()
}

func (n *WindowsToastNotifier) getGroup() string {
	n.mu.RLock()
	group := n.group
	n.mu.RUnlock()
	if group == "" {
		return DefaultAppName
	}
	return group
}

// NewWindowsToastNotifier 创建 Toast 通知器；fallback 为空时使用经典 Windows 通知器。
func NewWindowsToastNotifier(aumid string, fallback Notifier) *WindowsToastNotifier {
	if fallback == nil {
		fallback = NewWindowsNotifier()
	}
	return &WindowsToastNotifier{
		aumid:    strings.TrimSpace(aumid),
		fallback: fallback,
		show:     showWinRTToast,
	}
}

// Show 发送 Toast；失败时回退经典通知路径。
func (n *WindowsToastNotifier) Show(msg ipc.NotifyMsg) error {
	if n == nil {
		return NewWindowsNotifier().Show(msg)
	}
	fallback := n.fallback
	if fallback == nil {
		fallback = NewWindowsNotifier()
	}
	if strings.TrimSpace(n.aumid) == "" {
		return fallback.Show(msg)
	}

	tag := normalizeToastTag(msg.ID)
	if tag == "" {
		tag = fmt.Sprintf("simple-tray-host-%d-%d", time.Now().UnixNano(), atomic.AddUint64(&toastTagSeq, 1))
	}
	group := n.getGroup()
	iconSrc := ""
	if msg.Icon != "" {
		iconSrc = toastImageSource(msg.Icon)
	}
	toastXML := buildToastXML(msg, iconSrc)
	expireAt := toastExpirationDeadline(msg.ExpireAfter, time.Now())
	showFn := n.show
	if showFn == nil {
		showFn = showWinRTToast
	}
	if err := showFn(n.aumid, toastXML, tag, group, expireAt); err != nil {
		return fallback.Show(msg)
	}
	return nil
}

// toastExpirationDeadline 将相对毫秒的 expireAfter 转换为操作中心绝对过期时间。
// nil 或 <= 0 表示不设置 WinRT ExpirationTime，沿用系统默认保留策略。
func toastExpirationDeadline(expireAfter *int, now time.Time) *time.Time {
	if expireAfter == nil || *expireAfter <= 0 {
		return nil
	}
	deadline := now.Add(time.Duration(*expireAfter) * time.Millisecond)
	return &deadline
}

// Close 释放底层经典通知器持有的 Win32 资源。
func (n *WindowsToastNotifier) Close() error {
	if n == nil || n.fallback == nil {
		return nil
	}
	if closer, ok := n.fallback.(io.Closer); ok {
		return closer.Close()
	}
	if closer, ok := n.fallback.(interface{ Close() }); ok {
		closer.Close()
	}
	return nil
}

func toastImageSource(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if strings.HasPrefix(p, "//") {
		parts := strings.SplitN(strings.TrimPrefix(p, "//"), "/", 2)
		host := parts[0]
		rest := ""
		if len(parts) == 2 {
			rest = "/" + parts[1]
		}
		return (&url.URL{Scheme: "file", Host: host, Path: rest}).String()
	}
	return (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(p, "/")}).String()
}

func buildToastXML(msg ipc.NotifyMsg, iconSrc string) string {
	scenario := ""
	audio := ""
	switch strings.ToLower(msg.Urgency) {
	case "critical":
		scenario = ` scenario="urgent"`
		audio = `<audio loop="true"/>`
	case "low":
		audio = `<audio silent="true"/>`
	}

	duration := "short"
	if msg.Timeout != nil && (*msg.Timeout == 0 || *msg.Timeout > 5000) {
		duration = "long"
	}

	image := ""
	if iconSrc != "" {
		image = `<image placement="appLogoOverride" src="` + xmlEscape(iconSrc) + `"/>`
	}

	var b strings.Builder
	b.WriteString(`<toast duration="` + duration + `"` + scenario + `><visual><binding template="ToastGeneric">`)
	b.WriteString(`<text>` + xmlEscape(msg.Title) + `</text>`)
	b.WriteString(`<text>` + xmlEscape(msg.Body) + `</text>`)
	b.WriteString(image)
	b.WriteString(`</binding></visual>`)
	b.WriteString(audio)
	b.WriteString(`</toast>`)
	return b.String()
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// normalizeToastTag 将业务 ID 限制在 WinRT Toast Tag 安全的 63 个 UTF-16 码元内。
// 超长时保留可读前缀并追加稳定哈希，兼顾长度、可辨识性与同一 ID 的稳定映射。
func normalizeToastTag(id string) string {
	if len(utf16.Encode([]rune(id))) <= toastTagMaxUTF16 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	suffix := hex.EncodeToString(sum[:8])
	budget := toastTagMaxUTF16 - len(suffix) - 1

	var b strings.Builder
	used := 0
	for _, r := range id {
		n := utf16.RuneLen(r)
		if n < 1 {
			n = 1
		}
		if used+n > budget {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return b.String() + "-" + suffix
}

func newHString(s string) (ole.HString, error) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	if len(u16) == 0 {
		u16 = []uint16{0}
	}
	var h ole.HString
	hr, _, _ := procWindowsCreateString.Call(
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(uint32(len(u16)-1)),
		uintptr(unsafe.Pointer(&h)),
	)
	runtime.KeepAlive(u16)
	if hr != 0 {
		return 0, ole.NewError(hr)
	}
	return h, nil
}

// initWinRTOnThread 在当前锁定线程上初始化 WinRT。
// 返回是否需要配对调用 RoUninitialize：S_OK/S_FALSE 表示本次调用递增了初始化计数；
// RPC_E_CHANGED_MODE 表示线程已按其他 COM/WinRT 模型初始化（包括 COM-STA 线程），
// 不需要本次调用配对反初始化。
func initWinRTOnThread() (uninit bool, err error) {
	err = ole.RoInitialize(1)
	if err == nil {
		return true, nil
	}
	var oleErr *ole.OleError
	if errors.As(err, &oleErr) {
		switch oleErr.Code() {
		case toastHResultSFalse:
			return true, nil
		case toastHResultRPCChangedMode:
			return false, nil
		}
	}
	return false, err
}

func showWinRTToast(aumid, toastXML, tag, group string, expireAt *time.Time) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	uninit, err := initWinRTOnThread()
	if err != nil {
		return fmt.Errorf("RoInitialize: %w", err)
	}
	if uninit {
		// LIFO：COM Release 先执行，RoUninitialize 在解锁 OS 线程前执行。
		defer procRoUninitialize.Call()
	}

	appIDHString, err := newHString(aumid)
	if err != nil {
		return fmt.Errorf("create AUMID HSTRING: %w", err)
	}
	defer ole.DeleteHString(appIDHString)

	managerFactory, err := ole.RoGetActivationFactory(
		"Windows.UI.Notifications.ToastNotificationManager",
		ole.NewGUID(iidToastNotificationManagerStatics),
	)
	if err != nil {
		return fmt.Errorf("activate ToastNotificationManager: %w", err)
	}
	if managerFactory != nil {
		defer managerFactory.Release()
	}

	var notifier *toastNotifier
	managerStatics := (*iToastNotificationManagerStatics)(unsafe.Pointer(managerFactory))
	hr, _, _ := syscall.SyscallN(
		managerStatics.VTable().CreateToastNotifierWithId,
		uintptr(unsafe.Pointer(managerStatics)),
		uintptr(appIDHString),
		uintptr(unsafe.Pointer(&notifier)),
	)
	if hr != 0 {
		return fmt.Errorf("CreateToastNotifierWithId: %w", ole.NewError(hr))
	}
	if notifier != nil {
		defer notifier.Release()
	}

	doc, err := newToastXmlDocument()
	if err != nil {
		return fmt.Errorf("create XmlDocument: %w", err)
	}
	if doc != nil {
		defer doc.Release()
	}
	if err := doc.LoadXml(toastXML); err != nil {
		return fmt.Errorf("load toast XML: %w", err)
	}

	toastFactory, err := ole.RoGetActivationFactory(
		"Windows.UI.Notifications.ToastNotification",
		ole.NewGUID(iidToastNotificationFactory),
	)
	if err != nil {
		return fmt.Errorf("activate ToastNotification: %w", err)
	}
	if toastFactory != nil {
		defer toastFactory.Release()
	}

	var toast *toastNotification
	toastFactoryVtbl := (*iToastNotificationFactory)(unsafe.Pointer(toastFactory))
	hr, _, _ = syscall.SyscallN(
		toastFactoryVtbl.VTable().CreateToastNotification,
		uintptr(unsafe.Pointer(toastFactoryVtbl)),
		uintptr(unsafe.Pointer(doc)),
		uintptr(unsafe.Pointer(&toast)),
	)
	if hr != 0 {
		return fmt.Errorf("CreateToastNotification: %w", ole.NewError(hr))
	}
	if toast != nil {
		defer toast.Release()
	}

	if err := toast.setTagAndGroup(tag, group); err != nil {
		return fmt.Errorf("set toast tag/group: %w", err)
	}
	if expireAt != nil {
		if err := toast.setExpirationTime(*expireAt); err != nil {
			return fmt.Errorf("set toast expiration time: %w", err)
		}
	}
	if err := notifier.show(toast); err != nil {
		return fmt.Errorf("show toast: %w", err)
	}
	return nil
}

const (
	iidToastNotificationManagerStatics = "{50ac103f-d235-4598-bbef-98fe4d1a3ad4}"
	iidToastNotificationFactory        = "{04124b20-82c6-4229-b109-fd9ed4662b53}"
	iidToastNotification               = "{997e2675-059e-4e60-8b06-1760917c8b80}"
	iidToastNotification2              = "{9dfb9fd1-143a-490e-90bf-b9fba7132de7}"
	iidToastNotifier                   = "{75927b93-03f3-41ec-91d3-6e5bac1b38e7}"
	iidXmlDocumentIO                   = "{6cd0e74e-ee65-4489-9ebf-ca43e87ba637}"
	iidPropertyValueStatics            = "{629bdbc8-d932-4ff4-96b9-8d96c5c1e858}"
	iidReferenceDateTime               = "{5541d8a7-497c-5aa4-86fc-7713adbf2a2c}"
	winRTDateTimeUnixEpochOffset       = int64(116444736000000000)
)

type iToastNotificationManagerStatics struct {
	ole.IInspectable
}

type iToastNotificationManagerStaticsVtbl struct {
	ole.IInspectableVtbl
	CreateToastNotifier       uintptr
	CreateToastNotifierWithId uintptr
	GetTemplateContent        uintptr
}

func (v *iToastNotificationManagerStatics) VTable() *iToastNotificationManagerStaticsVtbl {
	return (*iToastNotificationManagerStaticsVtbl)(unsafe.Pointer(v.RawVTable))
}

type iToastNotificationFactory struct {
	ole.IInspectable
}

type iToastNotificationFactoryVtbl struct {
	ole.IInspectableVtbl
	CreateToastNotification uintptr
}

func (v *iToastNotificationFactory) VTable() *iToastNotificationFactoryVtbl {
	return (*iToastNotificationFactoryVtbl)(unsafe.Pointer(v.RawVTable))
}

type toastNotification struct {
	ole.IUnknown
}

type iToastNotification struct {
	ole.IInspectable
}

type iToastNotificationVtbl struct {
	ole.IInspectableVtbl
	GetContent        uintptr
	SetExpirationTime uintptr
	GetExpirationTime uintptr
	AddDismissed      uintptr
	RemoveDismissed   uintptr
	AddActivated      uintptr
	RemoveActivated   uintptr
	AddFailed         uintptr
	RemoveFailed      uintptr
}

func (v *iToastNotification) VTable() *iToastNotificationVtbl {
	return (*iToastNotificationVtbl)(unsafe.Pointer(v.RawVTable))
}

func (t *toastNotification) setExpirationTime(when time.Time) error {
	itf, err := t.QueryInterface(ole.NewGUID(iidToastNotification))
	if err != nil {
		return err
	}
	if itf != nil {
		defer itf.Release()
	}
	boxed, err := newDateTimeReference(when)
	if err != nil {
		return err
	}
	defer boxed.Release()
	v := (*iToastNotification)(unsafe.Pointer(itf))
	hr, _, _ := syscall.SyscallN(
		v.VTable().SetExpirationTime,
		uintptr(unsafe.Pointer(v)),
		uintptr(unsafe.Pointer(boxed)),
	)
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

// toWinRTDateTime 将时间转换为 Windows.Foundation.DateTime（自 1601-01-01 UTC 起的
// 100 纳秒刻度数）。
func toWinRTDateTime(t time.Time) int64 {
	t = t.UTC()
	return t.Unix()*10_000_000 + int64(t.Nanosecond())/100 + winRTDateTimeUnixEpochOffset
}

// newDateTimeReference 通过 Windows.Foundation.PropertyValue.CreateDateTime 注册 boxed
// 日期时间值，再 QueryInterface 取得 ToastNotification.ExpirationTime 所需的
// IReference<DateTime> 接口指针；PropertyValue.CreateDateTime 直接返回的默认接口是
// IPropertyValue，不能直接当作 IReference<DateTime> 传入 WinRT。
func newDateTimeReference(when time.Time) (*iReferenceDateTime, error) {
	factory, err := ole.RoGetActivationFactory(
		"Windows.Foundation.PropertyValue",
		ole.NewGUID(iidPropertyValueStatics),
	)
	if err != nil {
		return nil, fmt.Errorf("activate PropertyValue: %w", err)
	}
	if factory != nil {
		defer factory.Release()
	}
	statics := (*iPropertyValueStatics)(unsafe.Pointer(factory))
	var boxed *ole.IInspectable
	hr, _, _ := syscall.SyscallN(
		statics.VTable().CreateDateTime,
		uintptr(unsafe.Pointer(statics)),
		uintptr(toWinRTDateTime(when)),
		uintptr(unsafe.Pointer(&boxed)),
	)
	if hr != 0 {
		return nil, ole.NewError(hr)
	}
	if boxed == nil {
		return nil, errors.New("PropertyValue.CreateDateTime returned nil")
	}
	itf, err := boxed.QueryInterface(ole.NewGUID(iidReferenceDateTime))
	boxed.Release()
	if err != nil {
		return nil, fmt.Errorf("query IReference<DateTime>: %w", err)
	}
	if itf == nil {
		return nil, errors.New("IReference<DateTime> query returned nil")
	}
	return (*iReferenceDateTime)(unsafe.Pointer(itf)), nil
}

type iReferenceDateTime struct {
	ole.IInspectable
}

type iReferenceDateTimeVtbl struct {
	ole.IInspectableVtbl
	GetValue uintptr
}

func (v *iReferenceDateTime) VTable() *iReferenceDateTimeVtbl {
	return (*iReferenceDateTimeVtbl)(unsafe.Pointer(v.RawVTable))
}

type iPropertyValueStatics struct {
	ole.IInspectable
}

type iPropertyValueStaticsVtbl struct {
	ole.IInspectableVtbl
	CreateEmpty       uintptr
	CreateUInt8       uintptr
	CreateInt16       uintptr
	CreateUInt16      uintptr
	CreateInt32       uintptr
	CreateUInt32      uintptr
	CreateInt64       uintptr
	CreateUInt64      uintptr
	CreateSingle      uintptr
	CreateDouble      uintptr
	CreateChar16      uintptr
	CreateBoolean     uintptr
	CreateString      uintptr
	CreateInspectable uintptr
	CreateGuid        uintptr
	CreateDateTime    uintptr
}

func (v *iPropertyValueStatics) VTable() *iPropertyValueStaticsVtbl {
	return (*iPropertyValueStaticsVtbl)(unsafe.Pointer(v.RawVTable))
}

type iToastNotification2 struct {
	ole.IInspectable
}

type iToastNotification2Vtbl struct {
	ole.IInspectableVtbl
	SetTag           uintptr
	Tag              uintptr
	SetGroup         uintptr
	Group            uintptr
	SetSuppressPopup uintptr
	SuppressPopup    uintptr
}

func (v *iToastNotification2) VTable() *iToastNotification2Vtbl {
	return (*iToastNotification2Vtbl)(unsafe.Pointer(v.RawVTable))
}

func (t *toastNotification) setTagAndGroup(tag, group string) error {
	itf, err := t.QueryInterface(ole.NewGUID(iidToastNotification2))
	if err != nil {
		return err
	}
	if itf != nil {
		defer itf.Release()
	}
	v := (*iToastNotification2)(unsafe.Pointer(itf))
	if err := setHStringProperty(v.VTable().SetTag, v, tag); err != nil {
		return err
	}
	return setHStringProperty(v.VTable().SetGroup, v, group)
}

func setHStringProperty(proc uintptr, this *iToastNotification2, value string) error {
	h, err := newHString(value)
	if err != nil {
		return err
	}
	defer ole.DeleteHString(h)
	hr, _, _ := syscall.SyscallN(proc, uintptr(unsafe.Pointer(this)), uintptr(h))
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

type toastNotifier struct {
	ole.IUnknown
}

type iToastNotifier struct {
	ole.IInspectable
}

type iToastNotifierVtbl struct {
	ole.IInspectableVtbl
	Show                           uintptr
	Hide                           uintptr
	GetSetting                     uintptr
	AddToSchedule                  uintptr
	RemoveFromSchedule             uintptr
	GetScheduledToastNotifications uintptr
}

func (v *iToastNotifier) VTable() *iToastNotifierVtbl {
	return (*iToastNotifierVtbl)(unsafe.Pointer(v.RawVTable))
}

func (n *toastNotifier) show(toast *toastNotification) error {
	itf, err := n.QueryInterface(ole.NewGUID(iidToastNotifier))
	if err != nil {
		return err
	}
	if itf != nil {
		defer itf.Release()
	}
	v := (*iToastNotifier)(unsafe.Pointer(itf))
	hr, _, _ := syscall.SyscallN(v.VTable().Show, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(toast)))
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

type toastXmlDocument struct {
	ole.IUnknown
}

type iXmlDocumentIO struct {
	ole.IInspectable
}

type iXmlDocumentIOVtbl struct {
	ole.IInspectableVtbl
	LoadXml             uintptr
	LoadXmlWithSettings uintptr
	SaveToFileAsync     uintptr
}

func (v *iXmlDocumentIO) VTable() *iXmlDocumentIOVtbl {
	return (*iXmlDocumentIOVtbl)(unsafe.Pointer(v.RawVTable))
}

func newToastXmlDocument() (*toastXmlDocument, error) {
	ins, err := ole.RoActivateInstance("Windows.Data.Xml.Dom.XmlDocument")
	if err != nil {
		return nil, err
	}
	return (*toastXmlDocument)(unsafe.Pointer(ins)), nil
}

func (d *toastXmlDocument) LoadXml(xml string) error {
	itf, err := d.QueryInterface(ole.NewGUID(iidXmlDocumentIO))
	if err != nil {
		return err
	}
	if itf != nil {
		defer itf.Release()
	}
	v := (*iXmlDocumentIO)(unsafe.Pointer(itf))
	h, err := newHString(xml)
	if err != nil {
		return err
	}
	defer ole.DeleteHString(h)
	hr, _, _ := syscall.SyscallN(v.VTable().LoadXml, uintptr(unsafe.Pointer(v)), uintptr(h))
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}
