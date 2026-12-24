//go:build windows

package notify

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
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

func writeTestPNG(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write png %q failed: %v", path, err)
	}
	return path
}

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

func TestWindowsNotifier_DefaultNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}
	if _, ok := n.(*WindowsNotifier); !ok {
		t.Fatalf("expected *WindowsNotifier, got %T", n)
	}
}

func TestCreateHICONFromPNGFile_ValidAndInvalid(t *testing.T) {
	dir := t.TempDir()

	if _, err := createHICONFromPNGFile(filepath.Join(dir, "missing.png")); err == nil {
		t.Fatal("expected error for missing icon file")
	}

	path := writeTestPNG(t, dir, "icon.png", encodeTestPNG(t, 32))
	hicon, err := createHICONFromPNGFile(path)
	if err != nil {
		t.Fatalf("createHICONFromPNGFile failed: %v", err)
	}
	if hicon == 0 {
		t.Fatal("expected non-zero HICON")
	}
	defer procDestroyIcon.Call(hicon)

	if balloonIconSize != 256 {
		t.Fatalf("balloonIconSize = %d, want 256", balloonIconSize)
	}
	width, height := testHICONDimensions(t, hicon)
	if width != 256 || height != 256 {
		t.Fatalf("HICON dimensions = %dx%d, want 256x256", width, height)
	}
}

func TestBalloonIconCache_ReusesAndRefreshes(t *testing.T) {
	dir := t.TempDir()
	path := writeTestPNG(t, dir, "icon.png", encodeTestPNG(t, 32))

	var cache balloonIconCache
	defer cache.close()

	first, err := cache.get(path)
	if err != nil {
		t.Fatalf("first get failed: %v", err)
	}
	if first == 0 {
		t.Fatal("expected non-zero HICON")
	}

	second, err := cache.get(path)
	if err != nil {
		t.Fatalf("second get failed: %v", err)
	}
	if second != first {
		t.Fatalf("expected cached HICON reuse: first=0x%x second=0x%x", first, second)
	}

	// 修改文件内容并推进 mtime，确保缓存失效并保留旧句柄到 Close。
	newData := encodeTestPNG(t, 64)
	if err := os.WriteFile(path, newData, 0o644); err != nil {
		t.Fatalf("rewrite png failed: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("chtimes failed: %v", err)
	}

	refreshed, err := cache.get(path)
	if err != nil {
		t.Fatalf("refreshed get failed: %v", err)
	}
	if refreshed == 0 || refreshed == first {
		t.Fatalf("expected refreshed HICON: old=0x%x new=0x%x", first, refreshed)
	}
	cache.mu.Lock()
	retiredCount := len(cache.retired)
	cache.mu.Unlock()
	if retiredCount != 1 {
		t.Fatalf("retired count = %d, want 1", retiredCount)
	}

	cache.close()
	cache.mu.Lock()
	entriesNil := cache.entries == nil
	retiredNil := cache.retired == nil
	cache.mu.Unlock()
	if !entriesNil || !retiredNil {
		t.Fatalf("expected close to clear cache: entriesNil=%v retiredNil=%v", entriesNil, retiredNil)
	}
	// Close 幂等
	cache.close()
}

func TestBalloonIconCache_InvalidPath(t *testing.T) {
	var cache balloonIconCache
	if _, err := cache.get(filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Fatal("expected error for missing icon path")
	}
	if _, err := cache.get(t.TempDir()); err == nil {
		t.Fatal("expected error for directory icon path")
	}
}

func TestWindowsNotifier_CloseClearsCacheWithoutWindow(t *testing.T) {
	dir := t.TempDir()
	path := writeTestPNG(t, dir, "icon.png", encodeTestPNG(t, 32))

	n := NewWindowsNotifier()
	if n.hwnd != 0 {
		t.Fatalf("expected new notifier hwnd = 0, got %d", n.hwnd)
	}
	if _, err := n.icons.get(path); err != nil {
		t.Fatalf("cache get failed: %v", err)
	}

	if err := n.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	n.icons.mu.Lock()
	if len(n.icons.entries) != 0 || len(n.icons.retired) != 0 {
		n.icons.mu.Unlock()
		t.Fatalf("expected Close to clear cache entries")
	}
	n.icons.mu.Unlock()

	if err := n.Close(); err != nil {
		t.Fatalf("expected repeated Close idempotent, got %v", err)
	}
}

func TestBalloonIconCache_ConcurrentGetAndClose(t *testing.T) {
	dir := t.TempDir()
	paths := []string{
		writeTestPNG(t, dir, "a.png", encodeTestPNG(t, 32)),
		writeTestPNG(t, dir, "b.png", encodeTestPNG(t, 64)),
	}
	var cache balloonIconCache
	var wg sync.WaitGroup
	const workers = 4

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				if _, err := cache.get(paths[(worker+i)%len(paths)]); err != nil {
					t.Errorf("get failed: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			cache.close()
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Wait()
	cache.close()
}

func TestNotificationInfoFlags(t *testing.T) {
	tests := []struct {
		name          string
		urgency       string
		hasCustomIcon bool
		want          uint32
	}{
		{name: "normal without icon", urgency: "normal", want: niifInfo},
		{name: "low without icon", urgency: "low", want: niifInfo},
		{name: "empty urgency without icon", urgency: "", want: niifInfo},
		{name: "critical without icon", urgency: "critical", want: niifError},
		{name: "critical uppercase without icon", urgency: "CRITICAL", want: niifError},
		{name: "normal with icon", urgency: "normal", hasCustomIcon: true, want: niifUser | niifLargeIcon},
		{name: "critical with icon", urgency: "critical", hasCustomIcon: true, want: niifUser | niifLargeIcon},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := notificationInfoFlags(tc.urgency, tc.hasCustomIcon); got != tc.want {
				t.Errorf("notificationInfoFlags(%q,%v) = 0x%x, want 0x%x", tc.urgency, tc.hasCustomIcon, got, tc.want)
			}
		})
	}
}
