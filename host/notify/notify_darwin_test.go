//go:build darwin

package notify

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"simple-tray-host/ipc"
)

// TestDarwinNotifier_DefaultNotifier 验证在 macOS 下 DefaultNotifier 返回合法的 DarwinNotifier。
func TestDarwinNotifier_DefaultNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}

	if _, ok := n.(*DarwinNotifier); !ok {
		t.Fatalf("expected *DarwinNotifier, got %T", n)
	}
}

// TestDarwinNotifier_ShowWithoutBundleReturnsError 验证未打包为 .app 时 Show 直接返回包含 Bundle 语义的错误，
// 不会进入 UNUserNotificationCenter 调用触发 Objective-C 异常导致进程终止。
func TestDarwinNotifier_ShowWithoutBundleReturnsError(t *testing.T) {
	n := NewDarwinNotifier()
	msg := ipc.NewNotifyMsg("unbundled-id", "Title", "Body", "", "normal", nil)

	err := n.Show(msg)
	if err == nil {
		t.Fatal("expected Show to fail when running outside an .app bundle")
	}
	if !strings.Contains(err.Error(), "CFBundleIdentifier") {
		t.Errorf("expected error to mention CFBundleIdentifier, got %q", err.Error())
	}
	if !strings.Contains(strings.ToLower(err.Error()), "bundle") {
		t.Errorf("expected error to mention bundle, got %q", err.Error())
	}
}

// setupDarwinObjc 加载 Objective-C 运行时并创建与当前 OS 线程绑定的 autorelease pool。
// NSAutoreleasePool 是线程局部的，测试期间必须固定 goroutine 到同一 OS 线程，并在结束时先 drain 再解锁。
func setupDarwinObjc(t *testing.T) *objcRuntime {
	t.Helper()

	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	runtime.LockOSThread()
	pool, err := rt.newAutoreleasePool()
	if err != nil {
		runtime.UnlockOSThread()
		t.Fatalf("newAutoreleasePool() error = %v", err)
	}
	t.Cleanup(func() {
		pool.drain()
		runtime.UnlockOSThread()
	})
	return rt
}

// TestObjcRuntime_StringRoundTrip 验证 NSString 创建与读取的 UTF-8 往返，
// 覆盖空串、中文、引号/反斜杠、换行与 emoji。
func TestObjcRuntime_StringRoundTrip(t *testing.T) {
	rt := setupDarwinObjc(t)

	cases := []string{
		"",
		"plain text",
		"中文通知标题与正文",
		`quote " and backslash \`,
		"line1\nline2\ttab",
		"emoji 🎉👍",
	}
	for _, want := range cases {
		obj, err := rt.newString(want)
		if err != nil {
			t.Fatalf("newString(%q) error = %v", want, err)
		}
		if obj == 0 {
			t.Fatalf("newString(%q) returned nil object", want)
		}

		got, err := rt.goString(obj)
		if err != nil {
			t.Fatalf("goString(%q) error = %v", want, err)
		}
		if got != want {
			t.Errorf("string round trip = %q, want %q", got, want)
		}
	}

	got, err := rt.goString(0)
	if err != nil {
		t.Errorf("goString(0) error = %v", err)
	}
	if got != "" {
		t.Errorf("goString(0) = %q, want empty string", got)
	}
}

// TestObjcRuntime_CurrentBundleIdentifierEmptyForTestBinary 验证裸测试二进制没有 CFBundleIdentifier，
// 这是 Show 未打包保护依赖的前提。
func TestObjcRuntime_CurrentBundleIdentifierEmptyForTestBinary(t *testing.T) {
	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	id, err := rt.currentBundleIdentifier()
	if err != nil {
		t.Fatalf("currentBundleIdentifier() error = %v", err)
	}
	if id != "" {
		t.Fatalf("expected empty bundle identifier for unbundled test binary, got %q", id)
	}
}

// TestObjcRuntime_NsErrorDescriptionNil 验证空 NSError 指针返回空描述而非崩溃。
func TestObjcRuntime_NsErrorDescriptionNil(t *testing.T) {
	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	if got := rt.nsErrorDescription(0); got != "" {
		t.Errorf("nsErrorDescription(0) = %q, want empty string", got)
	}
}

// TestUserNotifications_NewContentSetsTitleAndBody 验证标题与正文经 Objective-C 属性往返保持一致。
func TestUserNotifications_NewContentSetsTitleAndBody(t *testing.T) {
	rt := setupDarwinObjc(t)
	un, err := loadUserNotifications()
	if err != nil {
		t.Fatalf("loadUserNotifications() error = %v", err)
	}
	titleSel, err := rt.lookupSelector("title")
	if err != nil {
		t.Fatalf("lookupSelector(title) error = %v", err)
	}
	bodySel, err := rt.lookupSelector("body")
	if err != nil {
		t.Fatalf("lookupSelector(body) error = %v", err)
	}

	cases := []struct {
		title string
		body  string
	}{
		{"Hello", "World"},
		{"中文标题", "多行正文\n带引号 \"x\" 与反斜杠 \\"},
		{"", "仅设置正文"},
		{"仅设置标题", ""},
	}
	for _, tc := range cases {
		content, err := un.newContent(rt, tc.title, tc.body)
		if err != nil {
			t.Fatalf("newContent(%q, %q) error = %v", tc.title, tc.body, err)
		}

		gotTitle, err := readStringProperty(rt, content, titleSel)
		if err != nil {
			rt.releaseObject(content)
			t.Fatalf("read content.title error = %v", err)
		}
		gotBody, err := readStringProperty(rt, content, bodySel)
		if err != nil {
			rt.releaseObject(content)
			t.Fatalf("read content.body error = %v", err)
		}
		rt.releaseObject(content)

		if gotTitle != tc.title {
			t.Errorf("content.title = %q, want %q", gotTitle, tc.title)
		}
		if gotBody != tc.body {
			t.Errorf("content.body = %q, want %q", gotBody, tc.body)
		}
	}
}

// readStringProperty 发送无参 NSString 属性 getter 并将结果复制为 Go 字符串。
func readStringProperty(rt *objcRuntime, obj, sel uintptr) (string, error) {
	strObj, err := rt.sendIDs(obj, sel)
	if err != nil {
		return "", err
	}
	return rt.goString(strObj)
}

// TestDarwinNotifier_AttachIconRejectsInvalidFile 验证附件创建失败时返回错误，
// 覆盖文件不存在与不受支持的文件类型两种失败路径。
func TestDarwinNotifier_AttachIconRejectsInvalidFile(t *testing.T) {
	rt := setupDarwinObjc(t)
	un, err := loadUserNotifications()
	if err != nil {
		t.Fatalf("loadUserNotifications() error = %v", err)
	}
	content, err := un.newContent(rt, "标题", "正文")
	if err != nil {
		t.Fatalf("newContent() error = %v", err)
	}
	defer rt.releaseObject(content)

	dir := t.TempDir()
	unsupported := filepath.Join(dir, "icon.txt")
	if err := os.WriteFile(unsupported, []byte("not an image"), 0o600); err != nil {
		t.Fatalf("write unsupported icon fixture: %v", err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"missing file", filepath.Join(dir, "missing.png")},
		{"unsupported format", unsupported},
	}
	for _, tc := range cases {
		err := un.attachIcon(rt, content, tc.path)
		if err == nil {
			t.Errorf("attachIcon(%s) = nil, want error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), "attachment") {
			t.Errorf("attachIcon(%s) error = %q, want attachment context", tc.name, err)
		}
	}
}

// TestDarwinNotifier_IconFailureKeepsContentDeliverable 验证附件失败后内容对象仍可创建通知请求，
// 对应 Show 中图标降级为无图标通知的后续路径。
func TestDarwinNotifier_IconFailureKeepsContentDeliverable(t *testing.T) {
	rt := setupDarwinObjc(t)
	un, err := loadUserNotifications()
	if err != nil {
		t.Fatalf("loadUserNotifications() error = %v", err)
	}
	content, err := un.newContent(rt, "降级标题", "降级正文")
	if err != nil {
		t.Fatalf("newContent() error = %v", err)
	}
	defer rt.releaseObject(content)

	missingIcon := filepath.Join(t.TempDir(), "missing.png")
	if err := un.attachIcon(rt, content, missingIcon); err == nil {
		t.Fatal("attachIcon() = nil, want error for missing icon file")
	}

	request, err := un.newRequest(rt, "icon-fallback-id", content)
	if err != nil {
		t.Fatalf("newRequest() after icon failure error = %v", err)
	}
	if request == 0 {
		t.Fatal("newRequest() after icon failure returned nil")
	}
}

var (
	testBlockInvokeOnce sync.Once
	testBlockInvokeAddr uintptr
)

// testObjcBlockInvoke 仅作为非空 invoke 指针满足 Blocks ABI，测试中不会真正调用块。
func testObjcBlockInvoke() {}

func testBlockInvokePointer() uintptr {
	testBlockInvokeOnce.Do(func() {
		testBlockInvokeAddr = ffi.NewCallback(testObjcBlockInvoke)
	})
	return testBlockInvokeAddr
}

// objcBlockContext 加锁读取 liveObjcBlocks 中注册的上下文，供测试断言清理结果。
func objcBlockContext(block uintptr) (any, bool) {
	liveObjcBlocks.mu.Lock()
	defer liveObjcBlocks.mu.Unlock()
	ctx, ok := liveObjcBlocks.contexts[block]
	return ctx, ok
}

// TestObjcBlock_ReleaseDisposesContext 验证 newBlock 注册的上下文在 _Block_release
// 触发 dispose 回调（disposeObjcBlock）后被清理。
func TestObjcBlock_ReleaseDisposesContext(t *testing.T) {
	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	ctx := new(int)
	block, err := rt.newBlock(testBlockInvokePointer(), ctx)
	if err != nil {
		t.Fatalf("newBlock() error = %v", err)
	}
	if block == 0 {
		t.Fatal("newBlock() returned NULL")
	}
	if got, ok := objcBlockContext(block); !ok || got != ctx {
		t.Fatalf("newBlock() did not register context: got %v, ok = %v", got, ok)
	}

	rt.releaseBlock(block)

	if got, ok := objcBlockContext(block); ok {
		t.Errorf("expected dispose to remove block context, still present: %v", got)
	}
}

// TestObjcBlock_AbortClearsContext 验证 abortBlock 清理 Go 侧上下文并释放块引用。
func TestObjcBlock_AbortClearsContext(t *testing.T) {
	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	block, err := rt.newBlock(testBlockInvokePointer(), new(int))
	if err != nil {
		t.Fatalf("newBlock() error = %v", err)
	}
	if _, ok := objcBlockContext(block); !ok {
		t.Fatal("newBlock() did not register context")
	}

	rt.abortBlock(block)

	if _, ok := objcBlockContext(block); ok {
		t.Error("expected abortBlock to clear block context")
	}
}

// TestObjcBlock_ForgetThenRelease 验证超时路径 forgetObjcBlock 只丢弃上下文，
// 之后系统侧最终释放触发 dispose 回调时仍可安全执行。
func TestObjcBlock_ForgetThenRelease(t *testing.T) {
	rt, err := loadObjcRuntime()
	if err != nil {
		t.Fatalf("loadObjcRuntime() error = %v", err)
	}

	block, err := rt.newBlock(testBlockInvokePointer(), new(int))
	if err != nil {
		t.Fatalf("newBlock() error = %v", err)
	}

	forgetObjcBlock(block)
	if _, ok := objcBlockContext(block); ok {
		t.Fatal("expected forgetObjcBlock to remove block context")
	}

	// 模拟迟到的最终释放：dispose 删除不存在的键应为空操作，不应崩溃。
	rt.releaseBlock(block)
	if _, ok := objcBlockContext(block); ok {
		t.Error("expected block context to remain cleared after release")
	}
}

// TestObjcBlockLayout_MatchesBlocksABI 验证 Blocks ABI 结构尺寸与字段偏移，
// 保证手工构造的块描述符与系统 _Block_copy/_Block_release 解释一致。
func TestObjcBlockLayout_MatchesBlocksABI(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("Blocks ABI layout assertions assume 64-bit pointers")
	}
	if objcBlockHasCopyDispose != 1<<25 {
		t.Errorf("objcBlockHasCopyDispose = %d, want %d", objcBlockHasCopyDispose, 1<<25)
	}

	layoutChecks := []struct {
		field string
		got   uintptr
		want  uintptr
	}{
		{"Block_layout.isa", unsafe.Offsetof((objcBlockLayout{}).isa), 0},
		{"Block_layout.flags", unsafe.Offsetof((objcBlockLayout{}).flags), 8},
		{"Block_layout.reserved", unsafe.Offsetof((objcBlockLayout{}).reserved), 12},
		{"Block_layout.invoke", unsafe.Offsetof((objcBlockLayout{}).invoke), 16},
		{"Block_layout.descriptor", unsafe.Offsetof((objcBlockLayout{}).descriptor), 24},
	}
	for _, tc := range layoutChecks {
		if tc.got != tc.want {
			t.Errorf("%s offset = %d, want %d", tc.field, tc.got, tc.want)
		}
	}
	if got := unsafe.Sizeof(objcBlockLayout{}); got != 32 {
		t.Errorf("sizeof(Block_layout) = %d, want 32", got)
	}

	descriptorChecks := []struct {
		field string
		got   uintptr
		want  uintptr
	}{
		{"Block_descriptor.reserved", unsafe.Offsetof((objcBlockDescriptor{}).reserved), 0},
		{"Block_descriptor.size", unsafe.Offsetof((objcBlockDescriptor{}).size), 8},
		{"Block_descriptor.copy", unsafe.Offsetof((objcBlockDescriptor{}).copy), 16},
		{"Block_descriptor.dispose", unsafe.Offsetof((objcBlockDescriptor{}).dispose), 24},
	}
	for _, tc := range descriptorChecks {
		if tc.got != tc.want {
			t.Errorf("%s offset = %d, want %d", tc.field, tc.got, tc.want)
		}
	}
	if got := unsafe.Sizeof(objcBlockDescriptor{}); got != 32 {
		t.Errorf("sizeof(Block_descriptor) = %d, want 32", got)
	}
}
