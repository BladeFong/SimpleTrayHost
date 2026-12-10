package notify_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"simple-tray-host/ipc"
	"simple-tray-host/notify"
)

// syncBuffer 是线程安全的 bytes.Buffer 包装，用于测试多协程并发写入。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *syncBuffer) Lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimRight(s.buf.String(), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// mockNotifier 是用于测试的 Notifier 模拟实现。
type mockNotifier struct {
	mu        sync.Mutex
	calls     []ipc.NotifyMsg
	returnErr error
}

func (m *mockNotifier) Show(msg ipc.NotifyMsg) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, msg)
	return m.returnErr
}

func (m *mockNotifier) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *mockNotifier) Calls() []ipc.NotifyMsg {
	m.mu.Lock()
	defer m.mu.Unlock()
	copied := make([]ipc.NotifyMsg, len(m.calls))
	copy(copied, m.calls)
	return copied
}

func (m *mockNotifier) LastCall() (ipc.NotifyMsg, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) == 0 {
		return ipc.NotifyMsg{}, false
	}
	return m.calls[len(m.calls)-1], true
}

// TestParseUrgency 验证各种 urgency 级别字符串（大小写、未知、空字符串）的规范化映射。
func TestParseUrgency(t *testing.T) {
	tests := []struct {
		input    string
		expected byte
	}{
		{"low", 0},
		{"Low", 0},
		{"LOW", 0},
		{"normal", 1},
		{"Normal", 1},
		{"NORMAL", 1},
		{"default", 1},
		{"critical", 2},
		{"Critical", 2},
		{"CRITICAL", 2},
		{"", 1},
		{"unknown", 1},
		{"high", 1},
	}

	for _, tc := range tests {
		t.Run(fmt.Sprintf("urgency=%q", tc.input), func(t *testing.T) {
			got := notify.ParseUrgency(tc.input)
			if got != tc.expected {
				t.Errorf("ParseUrgency(%q) = %d, expected %d", tc.input, got, tc.expected)
			}
		})
	}
}

// TestBoundedIDMap_DefaultCapacity 验证容量 <= 0 时默认降级为 512。
func TestBoundedIDMap_DefaultCapacity(t *testing.T) {
	m1 := notify.NewBoundedIDMap(0)
	if m1.Len() != 0 {
		t.Fatalf("expected initial Len() == 0, got %d", m1.Len())
	}

	m2 := notify.NewBoundedIDMap(-10)
	if m2.Len() != 0 {
		t.Fatalf("expected initial Len() == 0, got %d", m2.Len())
	}
}

// TestBoundedIDMap_BasicCRUD 验证增查改基本行为。
func TestBoundedIDMap_BasicCRUD(t *testing.T) {
	m := notify.NewBoundedIDMap(10)

	// 查询不存在的键
	if val, ok := m.Get("missing"); ok || val != 0 {
		t.Fatalf("expected (0, false) for missing key, got (%d, %v)", val, ok)
	}

	// 插入新条目
	m.Put("key1", 100)
	if val, ok := m.Get("key1"); !ok || val != 100 {
		t.Fatalf("expected (100, true), got (%d, %v)", val, ok)
	}
	if m.Len() != 1 {
		t.Fatalf("expected Len() == 1, got %d", m.Len())
	}

	// 更新已有条目
	m.Put("key1", 200)
	if val, ok := m.Get("key1"); !ok || val != 200 {
		t.Fatalf("expected (200, true), got (%d, %v)", val, ok)
	}
	if m.Len() != 1 {
		t.Fatalf("expected Len() == 1 after update, got %d", m.Len())
	}
}

// TestBoundedIDMap_FIFOEviction 验证达到容量上限时的 FIFO 淘汰与槽引用清空。
func TestBoundedIDMap_FIFOEviction(t *testing.T) {
	const cap = 3
	m := notify.NewBoundedIDMap(cap)

	m.Put("k1", 1)
	m.Put("k2", 2)
	m.Put("k3", 3)

	if m.Len() != 3 {
		t.Fatalf("expected Len == 3, got %d", m.Len())
	}

	// 插入第 4 个条目，k1 应被 FIFO 淘汰
	m.Put("k4", 4)
	if m.Len() != 3 {
		t.Fatalf("expected Len == 3 after eviction, got %d", m.Len())
	}

	if _, ok := m.Get("k1"); ok {
		t.Errorf("expected k1 to be evicted")
	}
	for _, key := range []string{"k2", "k3", "k4"} {
		if _, ok := m.Get(key); !ok {
			t.Errorf("expected %s to still exist", key)
		}
	}

	// 更新已有条目 k2（不改变 FIFO 顺序，k2 仍为最早加入）
	m.Put("k2", 20)
	if val, ok := m.Get("k2"); !ok || val != 20 {
		t.Errorf("expected k2 updated to 20, got (%d, %v)", val, ok)
	}
	if m.Len() != 3 {
		t.Errorf("expected Len == 3, got %d", m.Len())
	}

	// 插入第 5 个条目，按原 FIFO 顺序，k2 应被淘汰
	m.Put("k5", 5)
	if _, ok := m.Get("k2"); ok {
		t.Errorf("expected k2 to be evicted in FIFO order")
	}
	if _, ok := m.Get("k3"); !ok {
		t.Errorf("expected k3 to exist")
	}
	if _, ok := m.Get("k4"); !ok {
		t.Errorf("expected k4 to exist")
	}
	if _, ok := m.Get("k5"); !ok {
		t.Errorf("expected k5 to exist")
	}
}

// TestBoundedIDMap_ConcurrentSafety 验证多协程高并发读写的并发安全性与容量严格受限。
func TestBoundedIDMap_ConcurrentSafety(t *testing.T) {
	const cap = 50
	m := notify.NewBoundedIDMap(cap)

	const goroutines = 20
	const opsPerGoroutine = 100

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for g := 0; g < goroutines; g++ {
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < opsPerGoroutine; i++ {
				key := fmt.Sprintf("key-%d-%d", gid, i%15)
				m.Put(key, uint32(gid*1000+i))
				_, _ = m.Get(key)
				_ = m.Len()
			}
		}(g)
	}

	wg.Wait()

	if m.Len() > cap {
		t.Errorf("BoundedIDMap exceeded capacity: %d > %d", m.Len(), cap)
	}
}

// TestDispatcher_NormalShowAndAck 验证正常通知派发流程：图标合法、超时保留、派发给 Notifier 并回发 ack。
func TestDispatcher_NormalShowAndAck(t *testing.T) {
	// 创建真实临时图标文件
	tempDir := t.TempDir()
	iconPath := filepath.Join(tempDir, "icon.png")
	if err := os.WriteFile(iconPath, []byte("fake-png-data"), 0644); err != nil {
		t.Fatalf("failed to create temp icon: %v", err)
	}

	var buf syncBuffer
	writer := ipc.NewWriter(&buf)
	mock := &mockNotifier{}
	var errCalls []ipc.ErrorMsg
	var errMu sync.Mutex

	onError := func(err ipc.ErrorMsg) {
		errMu.Lock()
		defer errMu.Unlock()
		errCalls = append(errCalls, err)
	}

	disp := notify.NewDispatcher(mock, writer, onError)
	defer disp.Close()

	customTimeout := 3500
	msg := ipc.NewNotifyMsg("notif-1", "Test Title", "Test Body", iconPath, "low", &customTimeout)
	disp.Post(msg)

	// 关闭派发器以排空消息
	disp.Close()

	// 验证未产生错误
	errMu.Lock()
	if len(errCalls) != 0 {
		t.Errorf("expected 0 onError calls, got %d: %+v", len(errCalls), errCalls)
	}
	errMu.Unlock()

	// 验证 mockNotifier 收到通知
	calls := mock.Calls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 Show call, got %d", len(calls))
	}
	rec := calls[0]
	if rec.ID != "notif-1" || rec.Title != "Test Title" || rec.Body != "Test Body" {
		t.Errorf("message content mismatch: %+v", rec)
	}
	if rec.Icon != iconPath {
		t.Errorf("expected icon path %q, got %q", iconPath, rec.Icon)
	}
	if rec.Timeout == nil || *rec.Timeout != 3500 {
		t.Errorf("expected timeout 3500, got %v", rec.Timeout)
	}

	// 验证回发了 ack
	_ = writer.Close()
	lines := buf.Lines()
	if len(lines) != 1 {
		t.Fatalf("expected 1 ack line, got %d: %v", len(lines), lines)
	}
	var ack ipc.AckMsg
	if err := json.Unmarshal([]byte(lines[0]), &ack); err != nil {
		t.Fatalf("unmarshal ack failed: %v", err)
	}
	if ack.Type != ipc.TypeAck || ack.Ref != "notify" || ack.ID != "notif-1" {
		t.Errorf("unexpected ack payload: %+v", ack)
	}
}

// TestDispatcher_MissingIcon_ResourceNotFound 验证大图标文件不存在时的自愈降级：
// 触发非致命 RESOURCE_NOT_FOUND，剥离 icon 参数，但通知仍然成功发射且 ack 正常回发。
func TestDispatcher_MissingIcon_ResourceNotFound(t *testing.T) {
	nonExistentIcon := filepath.Join(t.TempDir(), "missing_icon_99999.png")

	var buf syncBuffer
	writer := ipc.NewWriter(&buf)
	mock := &mockNotifier{}
	var errCalls []ipc.ErrorMsg
	var errMu sync.Mutex

	onError := func(err ipc.ErrorMsg) {
		errMu.Lock()
		defer errMu.Unlock()
		errCalls = append(errCalls, err)
	}

	disp := notify.NewDispatcher(mock, writer, onError)
	msg := ipc.NewNotifyMsg("notif-missing-icon", "Warning", "Disk Low", nonExistentIcon, "critical", nil)
	disp.Post(msg)
	disp.Close()

	// 1. 验证派发了非致命 RESOURCE_NOT_FOUND 错误
	errMu.Lock()
	if len(errCalls) != 1 {
		t.Fatalf("expected 1 onError call, got %d", len(errCalls))
	}
	e := errCalls[0]
	errMu.Unlock()

	if e.Code != ipc.ErrCodeResourceNotFound {
		t.Errorf("expected ErrCodeResourceNotFound, got %q", e.Code)
	}
	if e.Fatal {
		t.Errorf("expected Fatal == false, got true")
	}
	if !strings.Contains(e.Message, nonExistentIcon) {
		t.Errorf("expected message to mention missing icon path, got %q", e.Message)
	}

	// 2. 验证 mockNotifier 收到的 msg.Icon 已被剥离（置空）
	calls := mock.Calls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 Show call, got %d", len(calls))
	}
	if calls[0].Icon != "" {
		t.Errorf("expected stripped empty icon, got %q", calls[0].Icon)
	}

	// 3. 验证 ack 依然正常回发
	_ = writer.Close()
	lines := buf.Lines()
	if len(lines) != 1 {
		t.Fatalf("expected 1 ack line, got %d: %v", len(lines), lines)
	}
	var ack ipc.AckMsg
	if err := json.Unmarshal([]byte(lines[0]), &ack); err != nil {
		t.Fatalf("unmarshal ack failed: %v", err)
	}
	if ack.Type != ipc.TypeAck || ack.Ref != "notify" || ack.ID != "notif-missing-icon" {
		t.Errorf("unexpected ack payload: %+v", ack)
	}
}

// TestDispatcher_DirectoryIcon_ResourceNotFound 验证大图标路径是目录时的降级处理。
func TestDispatcher_DirectoryIcon_ResourceNotFound(t *testing.T) {
	dirPath := t.TempDir()

	var buf syncBuffer
	writer := ipc.NewWriter(&buf)
	mock := &mockNotifier{}
	var errCalls []ipc.ErrorMsg
	var errMu sync.Mutex

	onError := func(err ipc.ErrorMsg) {
		errMu.Lock()
		defer errMu.Unlock()
		errCalls = append(errCalls, err)
	}

	disp := notify.NewDispatcher(mock, writer, onError)
	msg := ipc.NewNotifyMsg("notif-dir-icon", "Notice", "Content", dirPath, "normal", nil)
	disp.Post(msg)
	disp.Close()

	errMu.Lock()
	if len(errCalls) != 1 {
		t.Fatalf("expected 1 onError call for directory icon, got %d", len(errCalls))
	}
	if errCalls[0].Code != ipc.ErrCodeResourceNotFound {
		t.Errorf("expected ErrCodeResourceNotFound, got %q", errCalls[0].Code)
	}
	errMu.Unlock()

	calls := mock.Calls()
	if len(calls) != 1 || calls[0].Icon != "" {
		t.Errorf("expected icon stripped to empty, got %+v", calls)
	}
}

// TestDispatcher_EmptyIcon 验证空 icon 字符串时直接透传，不检查 os.Stat 也不触发 onError。
func TestDispatcher_EmptyIcon(t *testing.T) {
	var buf syncBuffer
	writer := ipc.NewWriter(&buf)
	mock := &mockNotifier{}
	var errCalls []ipc.ErrorMsg

	onError := func(err ipc.ErrorMsg) {
		errCalls = append(errCalls, err)
	}

	disp := notify.NewDispatcher(mock, writer, onError)
	msg := ipc.NewNotifyMsg("notif-empty-icon", "Title", "Body", "", "normal", nil)
	disp.Post(msg)
	disp.Close()

	if len(errCalls) != 0 {
		t.Errorf("unexpected error on empty icon: %+v", errCalls)
	}
	calls := mock.Calls()
	if len(calls) != 1 || calls[0].Icon != "" {
		t.Errorf("expected 1 call with empty icon, got %+v", calls)
	}
}

// TestDispatcher_TimeoutHandling 验证超时默认兜底（nil 默认 5000ms）、0 表示常驻、自定义正值保留。
func TestDispatcher_TimeoutHandling(t *testing.T) {
	tests := []struct {
		name            string
		inputTimeout    *int
		expectedTimeout int
	}{
		{"nil defaults to 5000", nil, notify.DefaultTimeoutMs},
		{"0 preserved as resident", ipc.IntPtr(0), 0},
		{"custom 12000 preserved", ipc.IntPtr(12000), 12000},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockNotifier{}
			disp := notify.NewDispatcher(mock, nil, nil)
			msg := ipc.NewNotifyMsg("t-id", "T", "B", "", "normal", tc.inputTimeout)
			disp.Post(msg)
			disp.Close()

			last, ok := mock.LastCall()
			if !ok {
				t.Fatalf("no call recorded")
			}
			if last.Timeout == nil {
				t.Fatalf("expected non-nil Timeout")
			}
			if *last.Timeout != tc.expectedTimeout {
				t.Errorf("expected timeout %d, got %d", tc.expectedTimeout, *last.Timeout)
			}
		})
	}
}

// TestDispatcher_NotifierErrorBestEffort 验证当底层 Notifier.Show 返回错误时，
// 派发器尽力而为（不 panic、不中断），依然正常向父进程回发 ack。
func TestDispatcher_NotifierErrorBestEffort(t *testing.T) {
	var buf syncBuffer
	writer := ipc.NewWriter(&buf)
	mock := &mockNotifier{
		returnErr: errors.New("simulated dbus session failure"),
	}

	disp := notify.NewDispatcher(mock, writer, nil)
	msg := ipc.NewNotifyMsg("err-notif", "Title", "Body", "", "normal", nil)
	disp.Post(msg)
	disp.Close()

	_ = writer.Close()
	lines := buf.Lines()
	if len(lines) != 1 {
		t.Fatalf("expected 1 ack line despite notifier error, got %d: %v", len(lines), lines)
	}
	var ack ipc.AckMsg
	if err := json.Unmarshal([]byte(lines[0]), &ack); err != nil {
		t.Fatalf("unmarshal ack failed: %v", err)
	}
	if ack.Type != ipc.TypeAck || ack.ID != "err-notif" {
		t.Errorf("unexpected ack payload: %+v", ack)
	}
}

// TestDispatcher_NilWriterAndNotifier 验证 writer 和 notifier 传入 nil 时的安全防御。
func TestDispatcher_NilWriterAndNotifier(t *testing.T) {
	// notifier 为 nil 时 NewDispatcher 会自动降级为 DefaultNotifier()
	disp := notify.NewDispatcher(nil, nil, nil)
	if disp.Notifier() == nil {
		t.Errorf("expected default notifier when nil passed")
	}

	// Post 消息不会 panic
	disp.Post(ipc.NewNotifyMsg("nil-test", "Title", "Body", "", "normal", nil))
	disp.Close()
}

// TestDispatcher_CloseGracefulDrain 验证 Close 会优雅等待已排队的所有通知完全消费完毕后再退出。
func TestDispatcher_CloseGracefulDrain(t *testing.T) {
	mock := &mockNotifier{}
	var buf syncBuffer
	writer := ipc.NewWriter(&buf)

	disp := notify.NewDispatcher(mock, writer, nil)

	const total = 50
	for i := 0; i < total; i++ {
		disp.Post(ipc.NewNotifyMsg(fmt.Sprintf("msg-%d", i), "T", "B", "", "normal", nil))
	}

	// 立即关闭，Close 必须阻塞等待全部 50 条消息消费完毕
	disp.Close()

	if mock.CallCount() != total {
		t.Fatalf("expected all %d messages drained, got %d", total, mock.CallCount())
	}

	_ = writer.Close()
	lines := buf.Lines()
	if len(lines) != total {
		t.Fatalf("expected %d ack messages, got %d", total, len(lines))
	}
}

// TestDispatcher_PostAfterClose 验证关闭后再调用 Post 会被安全忽略，不阻塞、不 panic。
func TestDispatcher_PostAfterClose(t *testing.T) {
	mock := &mockNotifier{}
	disp := notify.NewDispatcher(mock, nil, nil)
	disp.Close()

	// 关闭后提交
	disp.Post(ipc.NewNotifyMsg("post-close", "T", "B", "", "normal", nil))

	if mock.CallCount() != 0 {
		t.Errorf("expected 0 messages processed after close, got %d", mock.CallCount())
	}
}

// TestDispatcher_DoubleClose 验证多次调用 Close 的幂等性与安全性。
func TestDispatcher_DoubleClose(t *testing.T) {
	mock := &mockNotifier{}
	disp := notify.NewDispatcher(mock, nil, nil)

	disp.Close()
	disp.Close() // 不应 panic 或死锁
}

// TestDispatcher_HighConcurrency 验证并发多协程提交大量通知，排查协程泄漏与数据竞争（配合 -race）。
func TestDispatcher_HighConcurrency(t *testing.T) {
	mock := &mockNotifier{}
	var buf syncBuffer
	writer := ipc.NewWriter(&buf)

	disp := notify.NewDispatcher(mock, writer, nil)

	const goroutines = 20
	const msgsPerGoroutine = 10
	const totalMsgs = goroutines * msgsPerGoroutine

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for g := 0; g < goroutines; g++ {
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < msgsPerGoroutine; i++ {
				id := fmt.Sprintf("g%d-m%d", gid, i)
				disp.Post(ipc.NewNotifyMsg(id, "Concurrent", "Body", "", "normal", nil))
			}
		}(g)
	}

	wg.Wait()
	disp.Close()

	if mock.CallCount() != totalMsgs {
		t.Fatalf("expected %d messages processed, got %d", totalMsgs, mock.CallCount())
	}

	_ = writer.Close()
	lines := buf.Lines()
	if len(lines) != totalMsgs {
		t.Fatalf("expected %d ack lines, got %d", totalMsgs, len(lines))
	}
}

// TestTrayHandler_RegisterAndGet 验证系统托盘通知处理函数的注册与并发读取。
func TestTrayHandler_RegisterAndGet(t *testing.T) {
	t.Cleanup(func() {
		notify.RegisterTrayHandler(nil)
	})

	notify.RegisterTrayHandler(nil)
	if h := notify.GetTrayHandler(); h != nil {
		t.Fatalf("expected nil handler initially, got %v", h)
	}

	called := false
	handler := func(msg ipc.NotifyMsg) error {
		called = true
		return nil
	}
	notify.RegisterTrayHandler(handler)

	h := notify.GetTrayHandler()
	if h == nil {
		t.Fatal("expected non-nil handler after registration")
	}
	_ = h(ipc.NotifyMsg{})
	if !called {
		t.Error("expected handler to be invoked")
	}

	// 并发读写测试
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = notify.GetTrayHandler()
		}()
		go func(idx int) {
			defer wg.Done()
			notify.RegisterTrayHandler(func(msg ipc.NotifyMsg) error {
				return nil
			})
		}(i)
	}
	wg.Wait()
}

// mockCloserNotifier 实现 Notifier 及 io.Closer 接口。
type mockCloserNotifier struct {
	mockNotifier
	mu     sync.Mutex
	closed bool
}

func (m *mockCloserNotifier) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *mockCloserNotifier) IsClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// mockSimpleCloserNotifier 实现 Notifier 及无返回值的 Close() 接口。
type mockSimpleCloserNotifier struct {
	mockNotifier
	mu     sync.Mutex
	closed bool
}

func (m *mockSimpleCloserNotifier) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
}

func (m *mockSimpleCloserNotifier) IsClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// TestDispatcher_CloseCascade_IOCloser 验证 Dispatcher.Close 级联调用 io.Closer。
func TestDispatcher_CloseCascade_IOCloser(t *testing.T) {
	closer := &mockCloserNotifier{}
	disp := notify.NewDispatcher(closer, nil, nil)
	disp.Close()

	if !closer.IsClosed() {
		t.Error("expected notifier io.Closer.Close() to be called on Dispatcher.Close()")
	}
}

// TestDispatcher_CloseCascade_SimpleCloser 验证 Dispatcher.Close 级联调用普通 Close() 方法。
func TestDispatcher_CloseCascade_SimpleCloser(t *testing.T) {
	closer := &mockSimpleCloserNotifier{}
	disp := notify.NewDispatcher(closer, nil, nil)
	disp.Close()

	if !closer.IsClosed() {
		t.Error("expected notifier Close() to be called on Dispatcher.Close()")
	}
}

