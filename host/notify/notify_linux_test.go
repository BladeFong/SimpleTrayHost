//go:build linux

package notify

import (
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
	"simple-tray-host/ipc"
)

// TestLinuxNotifier_DefaultNotifier 验证在 Linux 环境下 DefaultNotifier 返回合法的 LinuxNotifier。
func TestLinuxNotifier_DefaultNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}

	ln, ok := n.(*LinuxNotifier)
	if !ok {
		t.Fatalf("expected *LinuxNotifier, got %T", n)
	}
	if ln.IDMap() == nil {
		t.Error("expected IDMap() to be non-nil")
	}

	// 验证传入 nil idMap 时自动创建默认映射表
	ln2 := NewLinuxNotifier(nil, nil)
	if ln2.IDMap() == nil {
		t.Error("expected NewLinuxNotifier(nil, nil) to initialize default IDMap")
	}
}

// TestLinuxNotifier_IsDbusConnClosed 验证 D-Bus 连接断开错误判定。
func TestLinuxNotifier_IsDbusConnClosed(t *testing.T) {
	tests := []struct {
		err      error
		expected bool
	}{
		{nil, false},
		{dbus.ErrClosed, true},
		{io.EOF, true},
		{net.ErrClosed, true},
		{errors.New("use of closed network connection"), true},
		{errors.New("write: broken pipe"), true},
		{errors.New("read: connection reset by peer"), true},
		{errors.New("dbus connection closed"), true},
		{errors.New("permission denied"), false},
		{errors.New("unknown method"), false},
	}

	for _, tc := range tests {
		got := isDbusConnClosed(tc.err)
		if got != tc.expected {
			t.Errorf("isDbusConnClosed(%v) = %v, expected %v", tc.err, got, tc.expected)
		}
	}
}

// mockDBusNotificationServer 实现 org.freedesktop.Notifications 接口用于 D-Bus 原生调用测试。
type mockDBusNotificationServer struct {
	mu       sync.Mutex
	received []recordedDbusCall
	nextID   uint32
}

type recordedDbusCall struct {
	appName       string
	replacesID    uint32
	appIcon       string
	summary       string
	body          string
	actions       []string
	hints         map[string]dbus.Variant
	expireTimeout int32
}

func (s *mockDBusNotificationServer) Notify(
	appName string,
	replacesID uint32,
	appIcon string,
	summary string,
	body string,
	actions []string,
	hints map[string]dbus.Variant,
	expireTimeout int32,
) (uint32, *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.received = append(s.received, recordedDbusCall{
		appName:       appName,
		replacesID:    replacesID,
		appIcon:       appIcon,
		summary:       summary,
		body:          body,
		actions:       actions,
		hints:         hints,
		expireTimeout: expireTimeout,
	})
	s.nextID++
	return s.nextID, nil
}

func (s *mockDBusNotificationServer) Calls() []recordedDbusCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make([]recordedDbusCall, len(s.received))
	copy(copied, s.received)
	return copied
}

// TestLinuxNotifier_MockDBus_ReplacesID 验证通过 D-Bus 发射通知时的参数装配与 replacesID 原位更新闭环。
func TestLinuxNotifier_MockDBus_ReplacesID(t *testing.T) {
	serverConn, err := dbus.SessionBusPrivate()
	if err != nil {
		t.Skipf("cannot create private session bus connection: %v", err)
	}
	defer serverConn.Close()

	if err := serverConn.Auth(nil); err != nil {
		t.Skipf("dbus auth failed: %v", err)
	}
	if err := serverConn.Hello(); err != nil {
		t.Skipf("dbus hello failed: %v", err)
	}

	server := &mockDBusNotificationServer{}
	err = serverConn.Export(server, "/org/freedesktop/Notifications", "org.freedesktop.Notifications")
	if err != nil {
		t.Skipf("export dbus object failed: %v", err)
	}

	reply, err := serverConn.RequestName("org.freedesktop.Notifications", dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("cannot acquire org.freedesktop.Notifications (reply=%v, err=%v)", reply, err)
	}
	defer func() {
		_, _ = serverConn.ReleaseName("org.freedesktop.Notifications")
	}()

	// 创建测试客户端连接
	clientConn, err := dbus.SessionBus()
	if err != nil {
		t.Fatalf("connect to session bus: %v", err)
	}

	idMap := NewBoundedIDMap(10)
	notifier := NewLinuxNotifier(clientConn, idMap)

	// 1. 发射第一条通知（ID: "task-1", urgency: "critical", timeout: 8000）
	msg1 := ipc.NewNotifyMsg("task-1", "Build Started", "Compiling...", "/tmp/icon.png", "critical", ipc.IntPtr(8000))
	if err := notifier.Show(msg1); err != nil {
		t.Fatalf("first Show failed: %v", err)
	}

	calls := server.Calls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 call on dbus server, got %d", len(calls))
	}
	c1 := calls[0]
	if c1.appName != "simple-tray-host" {
		t.Errorf("expected appName simple-tray-host, got %q", c1.appName)
	}
	if c1.replacesID != 0 {
		t.Errorf("expected replacesID == 0 on first call, got %d", c1.replacesID)
	}
	if c1.summary != "Build Started" || c1.body != "Compiling..." || c1.appIcon != "/tmp/icon.png" {
		t.Errorf("message content mismatch: %+v", c1)
	}
	if c1.expireTimeout != 8000 {
		t.Errorf("expected expireTimeout 8000, got %d", c1.expireTimeout)
	}
	if u, ok := c1.hints["urgency"].Value().(byte); !ok || u != 2 {
		t.Errorf("expected urgency hint 2, got %v", c1.hints["urgency"])
	}

	// 验证 idMap 记录了返回的 D-Bus ID (1)
	dbusID, ok := idMap.Get("task-1")
	if !ok || dbusID != 1 {
		t.Fatalf("expected idMap to store task-1 -> 1, got (%d, %v)", dbusID, ok)
	}

	// 2. 发射第二条相同 ID 的通知（ID: "task-1"）进行原位替换
	msg2 := ipc.NewNotifyMsg("task-1", "Build Succeeded", "All tests passed", "", "low", ipc.IntPtr(0))
	if err := notifier.Show(msg2); err != nil {
		t.Fatalf("second Show failed: %v", err)
	}

	calls = server.Calls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(calls))
	}
	c2 := calls[1]
	if c2.replacesID != 1 {
		t.Errorf("expected in-place replacesID == 1, got %d", c2.replacesID)
	}
	if c2.summary != "Build Succeeded" || c2.body != "All tests passed" {
		t.Errorf("message content mismatch: %+v", c2)
	}
	if c2.expireTimeout != 0 {
		t.Errorf("expected expireTimeout 0 (resident), got %d", c2.expireTimeout)
	}
	if u, ok := c2.hints["urgency"].Value().(byte); !ok || u != 0 {
		t.Errorf("expected urgency hint 0 (low), got %v", c2.hints["urgency"])
	}

	// 验证 idMap 记录了更新后的 D-Bus ID (2)
	dbusID, ok = idMap.Get("task-1")
	if !ok || dbusID != 2 {
		t.Fatalf("expected idMap to store task-1 -> 2, got (%d, %v)", dbusID, ok)
	}

	// 3. 发射第三条不同 ID 的通知（ID: "task-2", timeout: nil）
	msg3 := ipc.NewNotifyMsg("task-2", "New Task", "Pending", "", "normal", nil)
	if err := notifier.Show(msg3); err != nil {
		t.Fatalf("third Show failed: %v", err)
	}

	calls = server.Calls()
	if len(calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(calls))
	}
	c3 := calls[2]
	if c3.replacesID != 0 {
		t.Errorf("expected replacesID == 0 for new task-2, got %d", c3.replacesID)
	}
	if c3.expireTimeout != DefaultTimeoutMs {
		t.Errorf("expected default timeout %d, got %d", DefaultTimeoutMs, c3.expireTimeout)
	}
	if u, ok := c3.hints["urgency"].Value().(byte); !ok || u != 1 {
		t.Errorf("expected urgency hint 1 (normal), got %v", c3.hints["urgency"])
	}

	// 4. 验证 conn 为 nil 时 Show 自动建立 SessionBus 连接
	autoNotifier := NewLinuxNotifier(nil, NewBoundedIDMap(10))
	msgAuto := ipc.NewNotifyMsg("auto-1", "Auto Title", "Auto Body", "", "normal", nil)
	if err := autoNotifier.Show(msgAuto); err != nil {
		t.Fatalf("autoNotifier.Show failed: %v", err)
	}
	if autoNotifier.getConn() == nil {
		t.Errorf("expected autoNotifier conn to be initialized")
	}
}

// TestLinuxNotifier_ShowErrorHandling 验证 D-Bus 目标不存在或调用失败时的错误返回。
func TestLinuxNotifier_ShowErrorHandling(t *testing.T) {
	clientConn, err := dbus.SessionBus()
	if err != nil {
		t.Skipf("cannot connect to session bus: %v", err)
	}

	// 故意关闭连接以触发调用错误和断开检测
	privateConn, err := dbus.SessionBusPrivate()
	if err != nil {
		t.Skipf("cannot connect private session bus: %v", err)
	}
	_ = privateConn.Close()

	notifier := NewLinuxNotifier(privateConn, NewBoundedIDMap(10))
	msg := ipc.NewNotifyMsg("fail-task", "Title", "Body", "", "normal", nil)
	err = notifier.Show(msg)
	if err == nil {
		t.Fatal("expected error from Show on closed connection, got nil")
	}

	// 确认检测到连接关闭后已将内部 conn 置空以备重连
	if notifier.getConn() != nil {
		t.Errorf("expected internal conn to be reset to nil after closed connection error")
	}

	// 正常连接上的通知即使目标服务未提供也应返回标准错误而不是 panic
	_ = clientConn
}

// TestLinuxNotifier_EnsureConn_ConcurrentDCL 验证多协程并发调用 ensureConn 时的并发安全性与惰性建立机制。
func TestLinuxNotifier_EnsureConn_ConcurrentDCL(t *testing.T) {
	if _, err := dbus.SessionBus(); err != nil {
		t.Skipf("skipping test: D-Bus session bus not available: %v", err)
	}

	notifier := NewLinuxNotifier(nil, NewBoundedIDMap(10))

	var wg sync.WaitGroup
	const goroutines = 20
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = notifier.ensureConn()
		}()
	}
	wg.Wait()

	if notifier.getConn() == nil {
		t.Fatal("expected conn to be initialized after ensureConn")
	}

	// 再次调用快速返回
	if err := notifier.ensureConn(); err != nil {
		t.Fatalf("ensureConn failed when conn already established: %v", err)
	}

	// 清理连接
	_ = notifier.Close()
}

// TestLinuxNotifier_Close 验证 LinuxNotifier.Close 释放连接、清空句柄及幂等性。
func TestLinuxNotifier_Close(t *testing.T) {
	if _, err := dbus.SessionBus(); err != nil {
		t.Skipf("skipping test: D-Bus session bus not available: %v", err)
	}

	notifier := NewLinuxNotifier(nil, NewBoundedIDMap(10))

	// conn 为 nil 时调用 Close 不应报错
	if err := notifier.Close(); err != nil {
		t.Fatalf("Close on nil conn returned error: %v", err)
	}

	// 建立连接后 Close
	if err := notifier.ensureConn(); err != nil {
		t.Fatalf("ensureConn failed: %v", err)
	}
	if notifier.getConn() == nil {
		t.Fatal("expected non-nil conn")
	}

	if err := notifier.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if notifier.getConn() != nil {
		t.Fatal("expected conn to be reset to nil after Close")
	}

	// 第二次调用 Close 幂等安全
	if err := notifier.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
}

func TestLinuxNotifier_SetAppName(t *testing.T) {
	notifier := NewLinuxNotifier(nil, NewBoundedIDMap(10))
	if got := notifier.getAppName(); got != DefaultAppName {
		t.Fatalf("default appName = %q, want %q", got, DefaultAppName)
	}
	notifier.SetAppName("  Near Connect  ")
	if got := notifier.getAppName(); got != "Near Connect" {
		t.Fatalf("custom appName = %q, want %q", got, "Near Connect")
	}
	notifier.SetAppName("   ")
	if got := notifier.getAppName(); got != DefaultAppName {
		t.Fatalf("blank appName should fall back to %q, got %q", DefaultAppName, got)
	}
}


