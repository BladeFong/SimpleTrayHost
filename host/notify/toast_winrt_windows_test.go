//go:build windows

package notify

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/go-ole/go-ole"
	"simple-tray-host/ipc"
)

// 本文件在真实 WinRT 对象上验证 HSTRING 封装、RoInitialize/RoUninitialize 配对以及
// Toast Tag/Group 互操作。全程不调用 ToastNotifier.Show，不产生可见通知。

// hresultOf 将 go-ole 的调用结果折算为原始 HRESULT；成功返回 S_OK(0)。
func hresultOf(err error) uintptr {
	if err == nil {
		return 0
	}
	var oleErr *ole.OleError
	if errors.As(err, &oleErr) {
		return oleErr.Code()
	}
	return 0xFFFFFFFF
}

// roInitState 探测当前线程的 WinRT 单线程套间状态，返回 RoInitialize(RO_INIT_SINGLETHREADED)
// 的原始 HRESULT，并在本次调用递增了初始化计数（S_OK / S_FALSE）时配对 RoUninitialize，
// 使线程回到探测前状态。RPC_E_CHANGED_MODE 表示线程已被以不兼容的方式初始化，
// 本次调用不改变计数。
func roInitState() uintptr {
	hr := hresultOf(ole.RoInitialize(1))
	if hr == 0 || hr == toastHResultSFalse {
		procRoUninitialize.Call()
	}
	return hr
}

// comInitState 同理探测当前线程的 COM 套间状态。
func comInitState(mode uint32) uintptr {
	hr := hresultOf(ole.CoInitializeEx(0, mode))
	if hr == 0 || hr == toastHResultSFalse {
		ole.CoUninitialize()
	}
	return hr
}

// withWinRTThread 在子测试自己的协程上锁定 OS 线程并初始化 WinRT；
// 结束时先配对反初始化，再解锁线程。
func withWinRTThread(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	uninit, err := initWinRTOnThread()
	if err != nil {
		runtime.UnlockOSThread()
		t.Skipf("当前环境无法初始化 WinRT: %v", err)
	}
	t.Cleanup(func() {
		if uninit {
			procRoUninitialize.Call()
		}
		runtime.UnlockOSThread()
	})
}

func TestNewHString_RoundTrip(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"空串", ""},
		{"ASCII", "Windows.UI.Notifications.ToastNotification"},
		{"中文", "通知"},
		{"Emoji 代理对", "中文😀🇨🇳👍🏽"},
		// 长度按 UTF-16 码元计时才能完整往返；若误用 rune 数，此用例会被截断
		{"超长且含代理对", strings.Repeat("标题😀", 2000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := newHString(tc.in)
			if err != nil {
				t.Fatalf("newHString(%q) 返回错误: %v", tc.in, err)
			}
			var got string
			if h != 0 {
				got = h.String()
				ole.DeleteHString(h)
			}
			if got != tc.in {
				t.Errorf("newHString(%q) 回读为 %q，长度应完整", tc.in, got)
			}
		})
	}
}

func TestNewHString_RejectsEmbeddedNUL(t *testing.T) {
	for _, in := range []string{"a\x00b", "\x00", "abc\x00"} {
		h, err := newHString(in)
		if h != 0 {
			ole.DeleteHString(h)
			t.Errorf("newHString(%q) 返回了句柄 %#x，want 0", in, uintptr(h))
		}
		if err == nil {
			t.Errorf("newHString(%q) 应返回错误，实际成功", in)
		}
	}
}

// apartmentState 是当前 OS 线程的套间状态快照：WinRT 单线程视角与 COM 两种并发模型
// 各做一次（已配对平衡的）初始化探测的原始 HRESULT。
type apartmentState struct {
	ro     uintptr
	comSTA uintptr
	comMTA uintptr
}

func (s apartmentState) String() string {
	return fmt.Sprintf("ro=0x%08X comSTA=0x%08X comMTA=0x%08X", s.ro, s.comSTA, s.comMTA)
}

// probeApartment 探测当前线程的套间状态，探测本身不改变线程状态。
func probeApartment() apartmentState {
	return apartmentState{
		ro:     roInitState(),
		comSTA: comInitState(ole.COINIT_APARTMENTTHREADED),
		comMTA: comInitState(ole.COINIT_MULTITHREADED),
	}
}

// initCOMThread 在当前已锁定的线程上以指定模型初始化 COM，
// 返回基线快照与配对的清理函数。
func initCOMThread(t *testing.T, mode uint32) (apartmentState, func()) {
	t.Helper()
	// 平衡探测一次：线程若已被另一模型初始化，则无法构造目标前置状态
	if hr := comInitState(mode); hr != 0 && hr != toastHResultSFalse {
		t.Skipf("测试线程已被其他并发模型初始化 (hr=0x%08X)，无法构造前置状态", hr)
	}
	if err := ole.CoInitializeEx(0, mode); err != nil {
		t.Fatalf("CoInitializeEx: %v", err)
	}
	base := probeApartment()
	wantSTA, wantMTA := uintptr(toastHResultSFalse), uintptr(toastHResultRPCChangedMode)
	if mode == ole.COINIT_MULTITHREADED {
		wantSTA, wantMTA = wantMTA, wantSTA
	}
	if base.comSTA != wantSTA || base.comMTA != wantMTA {
		t.Fatalf("前置状态构造失败: %s, want comSTA=0x%08X comMTA=0x%08X", base, wantSTA, wantMTA)
	}
	return base, ole.CoUninitialize
}

// TestShowWinRTToast_ThreadApartmentPairing 借内嵌 NUL 的 AUMID（在 RoInitialize 之后、
// 任何 WinRT 激活之前确定性失败，不产生通知）验证：无论线程此前未初始化、已按 STA 还是
// 已按 MTA 初始化，连续调用 showWinRTToast 都不改变线程的套间状态——
// 即 RoInitialize/RoUninitialize 严格配对，既不泄漏初始化计数，也不多减计数。
func TestShowWinRTToast_ThreadApartmentPairing(t *testing.T) {
	const badAUMID = "com.example\x00invalid"
	const calls = 16

	cases := []struct {
		name string
		// prepare 构造线程前置状态，返回基线快照与清理函数
		prepare func(t *testing.T) (apartmentState, func())
	}{
		{
			name: "未初始化线程",
			prepare: func(t *testing.T) (apartmentState, func()) {
				base := probeApartment()
				if base != (apartmentState{}) {
					t.Skipf("基线线程未处于未初始化状态 (%s)，无法构造前置状态", base)
				}
				return base, func() {}
			},
		},
		{
			name: "已按 STA 初始化的线程",
			prepare: func(t *testing.T) (apartmentState, func()) {
				return initCOMThread(t, ole.COINIT_APARTMENTTHREADED)
			},
		},
		{
			name: "已按 MTA 初始化的线程",
			prepare: func(t *testing.T) (apartmentState, func()) {
				return initCOMThread(t, ole.COINIT_MULTITHREADED)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			before, cleanup := tc.prepare(t)
			defer cleanup()

			for i := 0; i < calls; i++ {
				err := showWinRTToast(badAUMID, "<toast/>", "tag", "group", nil)
				if err == nil {
					t.Fatal("内嵌 NUL 的 AUMID 应使 showWinRTToast 返回错误")
				}
				// 在 HSTRING 创建处失败，说明各前置状态下 RoInitialize 一律未阻断流程
				if !strings.Contains(err.Error(), "create AUMID HSTRING") {
					t.Fatalf("应在 RoInitialize 之后、HSTRING 创建处失败，实际: %v", err)
				}
			}
			if after := probeApartment(); after != before {
				t.Errorf("%d 次调用后线程套间状态改变: before %s, after %s", calls, before, after)
			}
		})
	}
}

// newWinRTToastForTest 按业务生成的 XML 创建一个未展示的 ToastNotification；
// 调用线程须已初始化 WinRT。
func newWinRTToastForTest(t *testing.T) *toastNotification {
	t.Helper()
	factory, err := ole.RoGetActivationFactory(
		"Windows.UI.Notifications.ToastNotification",
		ole.NewGUID(iidToastNotificationFactory),
	)
	if err != nil {
		t.Skipf("当前环境无法激活 ToastNotification 工厂: %v", err)
	}
	defer factory.Release()

	doc, err := newToastXmlDocument()
	if err != nil {
		t.Skipf("当前环境无法创建 XmlDocument: %v", err)
	}
	if doc != nil {
		defer doc.Release()
	}
	if err := doc.LoadXml(buildToastXML(ipc.NotifyMsg{Title: "T", Body: "B"}, "")); err != nil {
		t.Fatalf("业务生成的 Toast XML 被平台拒绝: %v", err)
	}

	var toast *toastNotification
	f := (*iToastNotificationFactory)(unsafe.Pointer(factory))
	hr, _, _ := syscall.SyscallN(
		f.VTable().CreateToastNotification,
		uintptr(unsafe.Pointer(f)),
		uintptr(unsafe.Pointer(doc)),
		uintptr(unsafe.Pointer(&toast)),
	)
	if hr != 0 || toast == nil {
		t.Fatalf("CreateToastNotification 失败: hr=0x%08X", uint32(hr))
	}
	return toast
}

// queryToastNotification2 取得 toast 的 IToastNotification2 接口指针，调用方负责 Release。
func queryToastNotification2(t *testing.T, toast *toastNotification) *iToastNotification2 {
	t.Helper()
	itf, err := toast.QueryInterface(ole.NewGUID(iidToastNotification2))
	if err != nil {
		t.Fatalf("查询 IToastNotification2 失败: %v", err)
	}
	return (*iToastNotification2)(unsafe.Pointer(itf))
}

// readToastHString 经属性访问器（accessor 为 vtable 槽位地址）回读 HSTRING 属性。
func readToastHString(t *testing.T, v *iToastNotification2, accessor uintptr) string {
	t.Helper()
	var out ole.HString
	hr, _, _ := syscall.SyscallN(accessor, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(&out)))
	if hr != 0 {
		t.Fatalf("读取 Toast 属性失败: hr=0x%08X", uint32(hr))
	}
	if out == 0 {
		return ""
	}
	defer ole.DeleteHString(out)
	return out.String()
}

// TestWinRT_SetTagAndGroupRoundTrip 在真实 ToastNotification 上回读 Tag / Group，
// 锁定 IToastNotification2 vtable 槽位与业务写入一致，并确认归一化后的 Tag 可被平台完整回读。
// readToastExpirationTicks 通过 IToastNotification.ExpirationTime getter 读取平台保存的
// Windows.Foundation.DateTime 刻度；未设置时返回 ok=false。
func readToastExpirationTicks(t *testing.T, toast *toastNotification) (int64, bool) {
	t.Helper()
	itf, err := toast.QueryInterface(ole.NewGUID(iidToastNotification))
	if err != nil {
		t.Fatalf("查询 IToastNotification 失败: %v", err)
	}
	if itf != nil {
		defer itf.Release()
	}
	v := (*iToastNotification)(unsafe.Pointer(itf))
	var ref *iReferenceDateTime
	hr, _, _ := syscall.SyscallN(
		v.VTable().GetExpirationTime,
		uintptr(unsafe.Pointer(v)),
		uintptr(unsafe.Pointer(&ref)),
	)
	if hr != 0 {
		t.Fatalf("读取 ExpirationTime 失败: hr=0x%08X", uint32(hr))
	}
	if ref == nil {
		return 0, false
	}
	defer ref.Release()
	var ticks int64
	hr, _, _ = syscall.SyscallN(
		ref.VTable().GetValue,
		uintptr(unsafe.Pointer(ref)),
		uintptr(unsafe.Pointer(&ticks)),
	)
	if hr != 0 {
		t.Fatalf("读取 IReference<DateTime>.Value 失败: hr=0x%08X", uint32(hr))
	}
	return ticks, true
}

// TestWinRT_SetExpirationTimeRoundTrip 在真实 ToastNotification 上验证 ExpirationTime
// 写入与回读，锁定 IToastNotification vtable 槽位与 PropertyValue.CreateDateTime 封装。
func TestWinRT_SetExpirationTimeRoundTrip(t *testing.T) {
	withWinRTThread(t)
	toast := newWinRTToastForTest(t)
	defer toast.Release()

	cases := []struct {
		name string
		when time.Time
	}{
		{"UTC 精确到秒", time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)},
		{"UTC 精确到 100ns", time.Date(2030, 1, 1, 0, 0, 0, 123456700, time.UTC)},
		{"非 UTC 时区转换", time.Date(2026, 12, 27, 20, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := toast.setExpirationTime(tc.when); err != nil {
				t.Fatalf("setExpirationTime(%v): %v", tc.when, err)
			}
			got, ok := readToastExpirationTicks(t, toast)
			if !ok {
				t.Fatal("ExpirationTime 未设置成功")
			}
			want := toWinRTDateTime(tc.when)
			if got != want {
				t.Errorf("ExpirationTime 刻度 = %d, want %d", got, want)
			}
		})
	}
}

func TestWinRT_SetTagAndGroupRoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		tag   string
		group string
	}{
		{"ASCII", "mytag", "mygroup"},
		{"中文与 Emoji", "标签😀", "分组"},
		{"63 码元（归一化上限，平台可完整回读）", strings.Repeat("a", toastTestTagMaxUnits), strings.Repeat("g", toastTestTagMaxUnits)},
		{"63 码元含代理对（归一化上限）", strings.Repeat("a", toastTestTagMaxUnits-2) + "😀", strings.Repeat("g", toastTestTagMaxUnits-2) + "😀"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withWinRTThread(t)
			toast := newWinRTToastForTest(t)
			defer toast.Release()
			if err := toast.setTagAndGroup(tc.tag, tc.group); err != nil {
				t.Fatalf("setTagAndGroup(%q, %q): %v", tc.tag, tc.group, err)
			}
			v := queryToastNotification2(t, toast)
			defer v.Release()
			if got := readToastHString(t, v, v.VTable().Tag); got != tc.tag {
				t.Errorf("Tag 回读 = %q, want %q", got, tc.tag)
			}
			if got := readToastHString(t, v, v.VTable().Group); got != tc.group {
				t.Errorf("Group 回读 = %q, want %q", got, tc.group)
			}
		})
	}

	t.Run("归一化后的超长 ID 可被平台完整回读，未归一化被拒绝", func(t *testing.T) {
		withWinRTThread(t)
		longID := strings.Repeat("id-", 30)
		normalized := normalizeToastTag(longID)
		if units := len(utf16.Encode([]rune(normalized))); units > toastTestTagMaxUnits {
			t.Fatalf("归一化结果占 %d 个 UTF-16 码元, want <= %d", units, toastTestTagMaxUnits)
		}
		toast := newWinRTToastForTest(t)
		defer toast.Release()
		if err := toast.setTagAndGroup(normalized, "simple-tray-host"); err != nil {
			t.Fatalf("归一化后的 Tag（%d 码元）应被平台接受: %v", len(utf16.Encode([]rune(normalized))), err)
		}
		v := queryToastNotification2(t, toast)
		defer v.Release()
		if got := readToastHString(t, v, v.VTable().Tag); got != normalized {
			t.Errorf("归一化 Tag 回读 = %q, want %q", got, normalized)
		}
		if err := toast.setTagAndGroup(longID, "simple-tray-host"); err == nil {
			t.Errorf("未归一化的超长 Tag（%d 码元）应被平台拒绝", len(utf16.Encode([]rune(longID))))
		}
	})
}
