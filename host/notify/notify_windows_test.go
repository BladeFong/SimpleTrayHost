//go:build windows

package notify

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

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
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for x := 0; x < 32; x++ {
		for y := 0; y < 32; y++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode failed: %v", err)
	}

	hicon, err := createHICONFromPNG(buf.Bytes())
	if err != nil {
		t.Fatalf("createHICONFromPNG failed: %v", err)
	}
	if hicon == 0 {
		t.Fatalf("expected non-zero HICON")
	}
	procDestroyIcon.Call(hicon)
}
