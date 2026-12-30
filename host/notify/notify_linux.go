//go:build linux

package notify

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"simple-tray-host/ipc"
)

// LinuxNotifier 通过 Session D-Bus 实现 Linux 下的原生桌面通知与原位更新。
type LinuxNotifier struct {
	mu      sync.Mutex
	conn    *dbus.Conn
	idMap   *BoundedIDMap
	appName string
}

// SetAppName 设置 D-Bus 通知来源名（app_name）；空串或全空白时回退 DefaultAppName。
func (n *LinuxNotifier) SetAppName(name string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	n.appName = strings.TrimSpace(name)
	n.mu.Unlock()
}

func (n *LinuxNotifier) getAppName() string {
	n.mu.Lock()
	name := n.appName
	n.mu.Unlock()
	if name == "" {
		return DefaultAppName
	}
	return name
}

// NewLinuxNotifier 使用指定的 D-Bus 连接和映射表创建 LinuxNotifier。
func NewLinuxNotifier(conn *dbus.Conn, idMap *BoundedIDMap) *LinuxNotifier {
	if idMap == nil {
		idMap = NewBoundedIDMap(DefaultIDMapCapacity)
	}
	return &LinuxNotifier{
		conn:  conn,
		idMap: idMap,
	}
}

// DefaultNotifier 返回 Linux 平台的默认 Notifier 实现。
func DefaultNotifier(aumid ...string) Notifier {
	conn, _ := dbus.SessionBus()
	return NewLinuxNotifier(conn, NewBoundedIDMap(DefaultIDMapCapacity))
}

// IDMap 返回 LinuxNotifier 内部维护的 ID 映射表。
func (n *LinuxNotifier) IDMap() *BoundedIDMap {
	return n.idMap
}

func (n *LinuxNotifier) getConn() *dbus.Conn {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.conn
}

// ensureConn 使用双重检查锁定（DCL）确保并发场景下安全地惰性建立或复用 D-Bus 连接。
func (n *LinuxNotifier) ensureConn() error {
	if n.getConn() != nil {
		return nil
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if n.conn != nil {
		return nil
	}

	conn, err := dbus.SessionBus()
	if err != nil {
		return fmt.Errorf("connect to dbus session bus: %w", err)
	}
	n.conn = conn
	return nil
}

// Close 释放并关闭 D-Bus 连接。
func (n *LinuxNotifier) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.conn != nil {
		err := n.conn.Close()
		n.conn = nil
		return err
	}
	return nil
}

func isDbusConnClosed(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, dbus.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	errMsg := strings.ToLower(err.Error())
	return strings.Contains(errMsg, "closed") ||
		strings.Contains(errMsg, "broken pipe") ||
		strings.Contains(errMsg, "connection reset")
}

// Show 向 Session Bus 的 /org/freedesktop/Notifications 发射桌面通知。
func (n *LinuxNotifier) Show(msg ipc.NotifyMsg) error {
	if err := n.ensureConn(); err != nil {
		return err
	}
	conn := n.getConn()
	if conn == nil {
		return fmt.Errorf("dbus session bus not available")
	}

	var replacesID uint32
	if msg.ID != "" && n.idMap != nil {
		if id, ok := n.idMap.Get(msg.ID); ok {
			replacesID = id
		}
	}

	urgencyVal := ParseUrgency(msg.Urgency)
	hints := map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(urgencyVal),
	}

	var expireTimeout int32 = DefaultTimeoutMs
	if msg.Timeout != nil {
		expireTimeout = int32(*msg.Timeout)
	}

	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	call := obj.Call(
		"org.freedesktop.Notifications.Notify", 0,
		n.getAppName(),
		replacesID,
		msg.Icon,
		msg.Title,
		msg.Body,
		[]string{},
		hints,
		expireTimeout,
	)
	if call.Err != nil {
		if isDbusConnClosed(call.Err) {
			n.mu.Lock()
			n.conn = nil
			n.mu.Unlock()
		}
		return fmt.Errorf("dbus notify call failed: %w", call.Err)
	}

	var dbusID uint32
	if err := call.Store(&dbusID); err != nil {
		if isDbusConnClosed(err) {
			n.mu.Lock()
			n.conn = nil
			n.mu.Unlock()
		}
		return fmt.Errorf("store dbus notification id: %w", err)
	}

	if msg.ID != "" && n.idMap != nil {
		n.idMap.Put(msg.ID, dbusID)
	}

	return nil
}
