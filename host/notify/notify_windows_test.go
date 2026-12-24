//go:build windows

package notify

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	testProcGetIconInfo  = user32.NewProc("GetIconInfo")
	testGDI32            = windows.NewLazySystemDLL("gdi32.dll")
	testProcGetObjectW   = testGDI32.NewProc("GetObjectW")
	testProcDeleteObject = testGDI32.NewProc("DeleteObject")
)

type testIconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

type testBitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

func encodeTestPNG(t *testing.T, size int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for x := 0; x < size; x++ {
		for y := 0; y < size; y++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode failed: %v", err)
	}
	return buf.Bytes()
}

func newTestHICON(t *testing.T) uintptr {
	t.Helper()
	hicon, err := createHICONFromPNG(encodeTestPNG(t, 32))
	if err != nil {
		t.Fatalf("createHICONFromPNG failed: %v", err)
	}
	if hicon == 0 {
		t.Fatal("expected non-zero HICON")
	}
	return hicon
}

func timeoutPtr(ms int) *int {
	return &ms
}

func snapshotLeases(tracker *balloonIconTracker) map[balloonIconKey]balloonIconLease {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	leases := make(map[balloonIconKey]balloonIconLease, len(tracker.leases))
	for key, lease := range tracker.leases {
		leases[key] = lease
	}
	return leases
}

// testHICONDimensions 读取 HICON 关联位图的像素尺寸，并负责释放 GetIconInfo 创建的位图。
func testHICONDimensions(t *testing.T, hicon uintptr) (int, int) {
	t.Helper()
	var info testIconInfo
	ret, _, err := testProcGetIconInfo.Call(hicon, uintptr(unsafe.Pointer(&info)))
	if ret == 0 {
		t.Fatalf("GetIconInfo failed: %v", err)
	}
	if info.hbmMask != 0 {
		defer testProcDeleteObject.Call(info.hbmMask)
	}
	if info.hbmColor != 0 {
		defer testProcDeleteObject.Call(info.hbmColor)
	}

	hbm := info.hbmColor
	if hbm == 0 {
		hbm = info.hbmMask
	}
	if hbm == 0 {
		t.Fatal("GetIconInfo returned no bitmap")
	}

	var bm testBitmap
	if n, _, err := testProcGetObjectW.Call(hbm, uintptr(unsafe.Sizeof(bm)), uintptr(unsafe.Pointer(&bm))); n == 0 {
		t.Fatalf("GetObjectW failed: %v", err)
	}
	return int(bm.bmWidth), int(bm.bmHeight)
}

// TestWindowsNotifier_DefaultNotifier 验证在 Windows 下 DefaultNotifier 返回合法的 WindowsNotifier。
func TestWindowsNotifier_DefaultNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}

	if _, ok := n.(*WindowsNotifier); !ok {
		t.Fatalf("expected *WindowsNotifier, got %T", n)
	}
}

// TestWindowsNotifier_CreateHICONFromPNG_Empty 验证空数据返回错误。
func TestWindowsNotifier_CreateHICONFromPNG_Empty(t *testing.T) {
	_, err := createHICONFromPNG(nil)
	if err == nil {
		t.Fatal("expected error for empty icon data, got nil")
	}
}

// TestWindowsNotifier_CreateHICONFromPNG_Valid 验证有效 PNG 数据转换句柄。
func TestWindowsNotifier_CreateHICONFromPNG_Valid(t *testing.T) {
	hicon, err := createHICONFromPNG(encodeTestPNG(t, 32))
	if err != nil {
		t.Fatalf("createHICONFromPNG failed: %v", err)
	}
	if hicon == 0 {
		t.Fatalf("expected non-zero HICON")
	}
	procDestroyIcon.Call(hicon)
}

// TestWindowsNotifier_CreateHICONFromPNG_Size 验证气泡通知 HICON 按 256×256 创建，
// 避免 PerMonitorV2 高 DPI 下 Shell_NotifyIconW(NIM_MODIFY) 因尺寸过小失败。
func TestWindowsNotifier_CreateHICONFromPNG_Size(t *testing.T) {
	const wantSize = 256
	if balloonIconSize != wantSize {
		t.Fatalf("balloonIconSize = %d, want %d", balloonIconSize, wantSize)
	}

	hicon, err := createHICONFromPNG(encodeTestPNG(t, wantSize))
	if err != nil {
		t.Fatalf("createHICONFromPNG failed: %v", err)
	}
	if hicon == 0 {
		t.Fatal("expected non-zero HICON")
	}
	defer procDestroyIcon.Call(hicon)

	width, height := testHICONDimensions(t, hicon)
	if width != wantSize || height != wantSize {
		t.Fatalf("HICON dimensions = %dx%d, want %dx%d", width, height, wantSize, wantSize)
	}
}

// TestWindowsNotifier_Close 验证 WindowsNotifier.Close 释放资源与幂等性。
func TestWindowsNotifier_Close(t *testing.T) {
	n := NewWindowsNotifier()
	if err := n.Close(); err != nil {
		t.Fatalf("expected nil error on first Close, got %v", err)
	}
	// 验证多次 Close 幂等安全
	if err := n.Close(); err != nil {
		t.Fatalf("expected nil error on second Close, got %v", err)
	}
}

// TestWindowsNotifier_CloseClearsTrackerWithoutWindow 验证仅走过托盘窗口挂接路径
// （hwnd 始终为 0）时，Close 仍会回收 tracker 中预置的常驻与定时租约。
func TestWindowsNotifier_CloseClearsTrackerWithoutWindow(t *testing.T) {
	n := NewWindowsNotifier()
	if n.hwnd != 0 {
		t.Fatalf("expected new notifier hwnd = 0, got %d", n.hwnd)
	}

	persistentKey := balloonIconKey{hwnd: 1, uid: 1}
	n.icons.replace(persistentKey, newTestHICON(t), timeoutPtr(0))

	timedKey := balloonIconKey{hwnd: 2, uid: 2}
	timeout := 1000
	n.icons.replace(timedKey, newTestHICON(t), &timeout)
	timedLease, ok := snapshotLeases(&n.icons)[timedKey]
	if !ok {
		t.Fatal("expected timed lease to be registered")
	}
	if timedLease.timer == nil {
		t.Fatal("expected positive timeout lease to have a release timer")
	}

	if err := n.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	if leases := snapshotLeases(&n.icons); len(leases) != 0 {
		t.Fatalf("expected Close with nil hwnd to clear all leases, got %+v", leases)
	}
	if timedLease.timer.Stop() {
		t.Error("expected Close to stop lease release timer")
	}
	if n.hwnd != 0 {
		t.Errorf("expected hwnd to remain 0, got %d", n.hwnd)
	}

	if err := n.Close(); err != nil {
		t.Fatalf("expected repeated Close to be idempotent, got %v", err)
	}
	if leases := snapshotLeases(&n.icons); len(leases) != 0 {
		t.Fatalf("expected repeated Close to keep leases empty, got %+v", leases)
	}
}

// TestNotificationInfoFlags 验证自定义图标与 urgency 对应的 NIIF 标志选择。
func TestNotificationInfoFlags(t *testing.T) {
	tests := []struct {
		name          string
		urgency       string
		hasCustomIcon bool
		want          uint32
	}{
		{name: "normal without icon", urgency: "normal", hasCustomIcon: false, want: niifInfo},
		{name: "low without icon", urgency: "low", hasCustomIcon: false, want: niifInfo},
		{name: "empty urgency without icon", urgency: "", hasCustomIcon: false, want: niifInfo},
		{name: "critical without icon", urgency: "critical", hasCustomIcon: false, want: niifError},
		{name: "critical uppercase without icon", urgency: "CRITICAL", hasCustomIcon: false, want: niifError},
		{name: "normal with icon", urgency: "normal", hasCustomIcon: true, want: niifUser | niifLargeIcon},
		{name: "critical with icon", urgency: "critical", hasCustomIcon: true, want: niifUser | niifLargeIcon},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := notificationInfoFlags(tc.urgency, tc.hasCustomIcon); got != tc.want {
				t.Errorf("notificationInfoFlags(%q, %v) = 0x%x, want 0x%x", tc.urgency, tc.hasCustomIcon, got, tc.want)
			}
		})
	}
}

// TestBalloonIconReleaseDelay 验证 HICON 延迟释放时长的边界：
// nil 走默认超时、0/负数常驻、短超时受最小保活下限约束、长超时叠加宽限时间。
func TestBalloonIconReleaseDelay(t *testing.T) {
	tests := []struct {
		name    string
		timeout *int
		want    time.Duration
	}{
		{name: "nil timeout clamps to min keepalive", timeout: nil, want: 30 * time.Second},
		{name: "zero timeout stays persistent", timeout: timeoutPtr(0), want: 0},
		{name: "negative timeout treated as persistent", timeout: timeoutPtr(-1000), want: 0},
		{name: "short timeout clamps to min keepalive", timeout: timeoutPtr(1000), want: 30 * time.Second},
		{name: "default timeout clamps to min keepalive", timeout: timeoutPtr(DefaultTimeoutMs), want: 30 * time.Second},
		{name: "exact min keepalive boundary", timeout: timeoutPtr(29000), want: 30 * time.Second},
		{name: "just above min keepalive boundary", timeout: timeoutPtr(29001), want: 30001 * time.Millisecond},
		{name: "long timeout adds release grace", timeout: timeoutPtr(60000), want: 61 * time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := balloonIconReleaseDelay(tc.timeout); got != tc.want {
				t.Errorf("balloonIconReleaseDelay() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestBalloonIconTracker_ReplaceSameKeyStopsOldTimer 验证同一托盘目标连续 replace 时
// 仅保留新租约、旧租约定时器被停止，且旧句柄的过期回调不会误删新租约。
func TestBalloonIconTracker_ReplaceSameKeyStopsOldTimer(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	key := balloonIconKey{hwnd: 1, uid: 1001}
	timeout := 1000

	h1 := newTestHICON(t)
	tracker.replace(key, h1, &timeout)

	first, ok := snapshotLeases(&tracker)[key]
	if !ok {
		t.Fatal("expected first lease to be registered")
	}
	if first.hicon != h1 {
		t.Fatalf("first lease hicon = 0x%x, want 0x%x", first.hicon, h1)
	}
	if first.timer == nil {
		t.Fatal("expected positive timeout lease to have a release timer")
	}

	h2 := newTestHICON(t)
	tracker.replace(key, h2, &timeout)

	leases := snapshotLeases(&tracker)
	if len(leases) != 1 {
		t.Fatalf("expected 1 lease after replace, got %d: %+v", len(leases), leases)
	}
	second, ok := leases[key]
	if !ok {
		t.Fatal("expected new lease under same key")
	}
	if second.hicon != h2 {
		t.Fatalf("second lease hicon = 0x%x, want 0x%x", second.hicon, h2)
	}
	if second.timer == nil {
		t.Fatal("expected new lease to have a release timer")
	}
	if second.timer == first.timer {
		t.Error("expected replace to create a fresh release timer")
	}
	if first.timer.Stop() {
		t.Error("expected old lease timer to be stopped when replaced")
	}

	tracker.releaseExpired(key, h1)
	leases = snapshotLeases(&tracker)
	if lease, ok := leases[key]; !ok || lease.hicon != h2 {
		t.Fatalf("stale releaseExpired removed or replaced new lease: %+v", leases)
	}
}

// TestBalloonIconTracker_ReplaceWithPersistentStopsTimer 验证从定时租约替换为常驻通知时，
// 旧定时器被停止且新租约不再持有定时器。
func TestBalloonIconTracker_ReplaceWithPersistentStopsTimer(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	key := balloonIconKey{hwnd: 1, uid: 1001}
	timeout := 1000

	h1 := newTestHICON(t)
	tracker.replace(key, h1, &timeout)
	oldLease, ok := snapshotLeases(&tracker)[key]
	if !ok || oldLease.timer == nil {
		t.Fatal("expected positive timeout lease with release timer")
	}

	h2 := newTestHICON(t)
	tracker.replace(key, h2, timeoutPtr(0))

	lease, ok := snapshotLeases(&tracker)[key]
	if !ok {
		t.Fatal("expected persistent lease to be registered")
	}
	if lease.hicon != h2 {
		t.Fatalf("lease hicon = 0x%x, want 0x%x", lease.hicon, h2)
	}
	if lease.timer != nil {
		t.Error("expected persistent lease to have no release timer")
	}
	if oldLease.timer.Stop() {
		t.Error("expected old lease timer to be stopped when replaced by persistent lease")
	}
}

// TestBalloonIconTracker_DifferentKeysIndependent 验证不同托盘目标的租约互不覆盖。
func TestBalloonIconTracker_DifferentKeysIndependent(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	keyA := balloonIconKey{hwnd: 1, uid: 1}
	keyB := balloonIconKey{hwnd: 2, uid: 2}
	timeout := 1000

	hA := newTestHICON(t)
	hB := newTestHICON(t)
	tracker.replace(keyA, hA, &timeout)
	tracker.replace(keyB, hB, &timeout)

	leases := snapshotLeases(&tracker)
	if len(leases) != 2 {
		t.Fatalf("expected 2 independent leases, got %d: %+v", len(leases), leases)
	}
	if leases[keyA].hicon != hA || leases[keyB].hicon != hB {
		t.Fatalf("lease hicons mismatch: %+v", leases)
	}
	if leases[keyA].timer == nil || leases[keyB].timer == nil {
		t.Fatal("expected both positive timeout leases to have release timers")
	}

	tracker.replace(keyA, 0, &timeout)
	leases = snapshotLeases(&tracker)
	if len(leases) != 1 {
		t.Fatalf("expected only keyA to be cleared, got %d leases: %+v", len(leases), leases)
	}
	if lease, ok := leases[keyB]; !ok || lease.hicon != hB {
		t.Fatalf("clearing keyA affected keyB lease: %+v", leases)
	}
}

// TestBalloonIconTracker_ReplaceWithZeroHiconClearsOldLease 验证 hicon==0 只清除旧租约，
// 不创建空租约、不影响其他目标，并停止旧定时器。
func TestBalloonIconTracker_ReplaceWithZeroHiconClearsOldLease(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	key := balloonIconKey{hwnd: 1, uid: 1}
	timeout := 1000

	tracker.replace(key, newTestHICON(t), &timeout)
	oldLease, ok := snapshotLeases(&tracker)[key]
	if !ok || oldLease.timer == nil {
		t.Fatal("expected positive timeout lease with release timer")
	}

	tracker.replace(key, 0, &timeout)
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected replace with zero hicon to clear old lease, got %+v", leases)
	}
	if oldLease.timer.Stop() {
		t.Error("expected old lease timer to be stopped after zero hicon replace")
	}

	// 空跟踪器收到 hicon==0 不应登记空租约。
	emptyKey := balloonIconKey{hwnd: 2, uid: 2}
	tracker.replace(emptyKey, 0, &timeout)
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected zero hicon on empty tracker to register nothing, got %+v", leases)
	}
}

// TestBalloonIconTracker_ReleaseExpiredRemovesMatchingLease 验证定时器到期回调会移除匹配租约，
// 且重复回调幂等。
func TestBalloonIconTracker_ReleaseExpiredRemovesMatchingLease(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	key := balloonIconKey{hwnd: 1, uid: 1}
	timeout := 1000
	h := newTestHICON(t)
	tracker.replace(key, h, &timeout)

	lease, ok := snapshotLeases(&tracker)[key]
	if !ok || lease.timer == nil {
		t.Fatal("expected positive timeout lease with release timer")
	}
	defer lease.timer.Stop()

	tracker.releaseExpired(key, h)
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected releaseExpired to remove matching lease, got %+v", leases)
	}

	// 重复回调不应重新建租约或 panic。
	tracker.releaseExpired(key, h)
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected repeated releaseExpired to be idempotent, got %+v", leases)
	}
}

// TestBalloonIconTracker_ReleaseExpiredIgnoresStaleHICON 验证携带已被取代旧句柄的
// 过期回调不会误删当前租约。
func TestBalloonIconTracker_ReleaseExpiredIgnoresStaleHICON(t *testing.T) {
	var tracker balloonIconTracker
	defer tracker.close()

	key := balloonIconKey{hwnd: 1, uid: 1}
	timeout := 1000

	hOld := newTestHICON(t)
	tracker.replace(key, hOld, &timeout)
	hNew := newTestHICON(t)
	tracker.replace(key, hNew, &timeout)

	tracker.releaseExpired(key, hOld)
	lease, ok := snapshotLeases(&tracker)[key]
	if !ok {
		t.Fatal("expected current lease to survive stale releaseExpired")
	}
	if lease.hicon != hNew {
		t.Fatalf("current lease hicon = 0x%x, want 0x%x", lease.hicon, hNew)
	}
}

// TestBalloonIconTracker_ReleaseExpiredAfterClose 验证 close 清空后迟到的过期回调不会
// 重新建租约或 panic。
func TestBalloonIconTracker_ReleaseExpiredAfterClose(t *testing.T) {
	var tracker balloonIconTracker

	key := balloonIconKey{hwnd: 1, uid: 1}
	timeout := 1000
	h := newTestHICON(t)
	tracker.replace(key, h, &timeout)
	tracker.close()

	tracker.releaseExpired(key, h)
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected releaseExpired after close to leave tracker empty, got %+v", leases)
	}
}

// TestBalloonIconTracker_CloseClearsAllLeases 验证 close 清空全部租约（含常驻租约）、
// 停止定时器、重复调用幂等，且 close 后可继续登记新租约。
func TestBalloonIconTracker_CloseClearsAllLeases(t *testing.T) {
	var tracker balloonIconTracker

	persistentKey := balloonIconKey{hwnd: 1, uid: 1}
	timedKey := balloonIconKey{hwnd: 2, uid: 2}
	timeout := 1000

	tracker.replace(persistentKey, newTestHICON(t), timeoutPtr(0))
	tracker.replace(timedKey, newTestHICON(t), &timeout)

	leases := snapshotLeases(&tracker)
	if len(leases) != 2 {
		t.Fatalf("expected 2 leases before close, got %d: %+v", len(leases), leases)
	}
	if leases[persistentKey].timer != nil {
		t.Error("expected persistent lease to have no release timer")
	}
	timer := leases[timedKey].timer
	if timer == nil {
		t.Fatal("expected timed lease to have a release timer")
	}

	tracker.close()
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected close to clear all leases, got %+v", leases)
	}
	if timer.Stop() {
		t.Error("expected close to stop lease release timer")
	}

	tracker.close()
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected repeated close to be idempotent, got %+v", leases)
	}

	// close 后 tracker 仍可重新登记并再次清理。
	tracker.replace(persistentKey, newTestHICON(t), timeoutPtr(0))
	if leases := snapshotLeases(&tracker); len(leases) != 1 {
		t.Fatalf("expected tracker to accept new lease after close, got %+v", leases)
	}
	tracker.close()
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected final close to clear new lease, got %+v", leases)
	}
}

// TestBalloonIconTracker_ConcurrentReplaceReleaseClose 并发执行 replace、releaseExpired、close，
// 在 Windows 目标配合 -race 验证无数据竞争，并在最终 close 后不残留租约。
func TestBalloonIconTracker_ConcurrentReplaceReleaseClose(t *testing.T) {
	pngData := encodeTestPNG(t, 32)
	keys := []balloonIconKey{
		{hwnd: 1, uid: 1},
		{hwnd: 2, uid: 2},
		{hwnd: 3, uid: 3},
	}
	const (
		workers    = 4
		iterations = 20
	)

	var tracker balloonIconTracker
	errCh := make(chan error, workers*iterations)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < iterations; i++ {
				hicon, err := createHICONFromPNG(pngData)
				if err != nil {
					errCh <- err
					return
				}
				key := keys[(worker+i)%len(keys)]
				timeout := 1000
				tracker.replace(key, hicon, &timeout)
				// 模拟定时器到期：先停掉尚未触发的定时器，再调用到期回调，避免测试遗留长延迟定时器。
				if lease, ok := snapshotLeases(&tracker)[key]; ok && lease.hicon == hicon && lease.timer != nil {
					lease.timer.Stop()
				}
				tracker.releaseExpired(key, hicon)
			}
		}(w)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 10; i++ {
			tracker.close()
			time.Sleep(time.Millisecond)
		}
	}()

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("createHICONFromPNG failed during concurrency test: %v", err)
	}

	tracker.close()
	if leases := snapshotLeases(&tracker); len(leases) != 0 {
		t.Fatalf("expected tracker to be empty after final close, got %+v", leases)
	}
}
