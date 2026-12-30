package notify

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"simple-tray-host/ipc"
)

const (
	// DefaultQueueSize 异步派发通道缓冲队列默认大小。
	DefaultQueueSize = 256

	// DefaultIDMapCapacity ID 映射表默认容量上限。
	DefaultIDMapCapacity = 512

	// DefaultTimeoutMs 默认通知超时毫秒数（5秒）。
	DefaultTimeoutMs = 5000

	// DefaultAppName 通知来源名/分组名未配置或为空时的兜底默认值。
	DefaultAppName = "simple-tray-host"
)

// AppNameSetter 由支持运行期设置通知来源名（Linux D-Bus app_name / Windows WinRT Toast group）的 Notifier 实现。
type AppNameSetter interface {
	SetAppName(name string)
}

// Notifier 定义跨平台通知发射器的抽象接口。
type Notifier interface {
	Show(msg ipc.NotifyMsg) error
}

// TrayNotificationHandler 定义附着于既有系统托盘图标上的通知处理函数接口。
type TrayNotificationHandler func(msg ipc.NotifyMsg) error

var (
	trayHandlerMu sync.RWMutex
	trayHandler   TrayNotificationHandler
)

// RegisterTrayHandler 注册已就绪的原生系统托盘通知通道（如 systray.ShowNotification）。
func RegisterTrayHandler(handler TrayNotificationHandler) {
	trayHandlerMu.Lock()
	defer trayHandlerMu.Unlock()
	trayHandler = handler
}

// GetTrayHandler 获取当前已注册的托盘通知处理器。
func GetTrayHandler() TrayNotificationHandler {
	trayHandlerMu.RLock()
	defer trayHandlerMu.RUnlock()
	return trayHandler
}

var (
	trayExternalIDMu sync.RWMutex
	trayExternalID   string
)

// RegisterTrayExternalID 记录传递给 systray.Options.ID 的稳定托盘标识，
// 供 Windows 气泡通知精确计算并匹配 NOTIFYICONDATA.uID（gogpu/systray v0.4+）。
func RegisterTrayExternalID(id string) {
	trayExternalIDMu.Lock()
	trayExternalID = id
	trayExternalIDMu.Unlock()
}

// GetTrayExternalID 返回已注册的外部托盘标识（未注册时为空串）。
func GetTrayExternalID() string {
	trayExternalIDMu.RLock()
	defer trayExternalIDMu.RUnlock()
	return trayExternalID
}

// ParseUrgency 解析 urgency 字符串，映射为规范化的紧急度级别：
// low: 0, normal/default: 1, critical: 2。
func ParseUrgency(urgency string) byte {
	switch strings.ToLower(urgency) {
	case "low":
		return 0
	case "critical":
		return 2
	case "normal":
		return 1
	default:
		return 1
	}
}

// BoundedIDMap 是一个具有固定容量上限的并发安全 FIFO 映射表，用于维护业务 ID 到平台通知 ID 的映射。
type BoundedIDMap struct {
	mu       sync.RWMutex
	capacity int
	order    []string
	items    map[string]uint32
}

// NewBoundedIDMap 创建指定容量上限的 BoundedIDMap。
func NewBoundedIDMap(capacity int) *BoundedIDMap {
	if capacity <= 0 {
		capacity = DefaultIDMapCapacity
	}
	return &BoundedIDMap{
		capacity: capacity,
		order:    make([]string, 0, capacity),
		items:    make(map[string]uint32, capacity),
	}
}

// Get 查询指定业务 key 对应的平台通知 ID。
func (m *BoundedIDMap) Get(key string) (uint32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	val, ok := m.items[key]
	return val, ok
}

// Put 设置业务 key 到平台通知 ID 的映射。
// 若 key 已存在，则更新值（不改变 FIFO 顺序）；
// 若 key 不存在且已达到容量上限，则按 FIFO 规则淘汰最早加入的条目。
func (m *BoundedIDMap) Put(key string, val uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.items[key]; exists {
		m.items[key] = val
		return
	}

	for len(m.items) >= m.capacity && len(m.order) > 0 {
		oldest := m.order[0]
		m.order[0] = ""
		m.order = m.order[1:]
		delete(m.items, oldest)
	}

	m.order = append(m.order, key)
	m.items[key] = val
}

// Len 返回当前映射表中的条目数量。
func (m *BoundedIDMap) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.items)
}

// Dispatcher 负责异步通知派发队列的生命周期与工作协程管理。
type Dispatcher struct {
	notifier  Notifier
	writer    *ipc.Writer
	onError   func(ipc.ErrorMsg)
	ch        chan ipc.NotifyMsg
	done      chan struct{}
	sendWg    sync.WaitGroup
	workerWg  sync.WaitGroup
	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
}

// NewDispatcher 创建并启动一个新的异步通知派发队列。
// 若 notifier 为 nil，则使用平台默认实现 DefaultNotifier()。
func NewDispatcher(notifier Notifier, writer *ipc.Writer, onError func(ipc.ErrorMsg)) *Dispatcher {
	if notifier == nil {
		notifier = DefaultNotifier()
	}
	d := &Dispatcher{
		notifier: notifier,
		writer:   writer,
		onError:  onError,
		ch:       make(chan ipc.NotifyMsg, DefaultQueueSize),
		done:     make(chan struct{}),
	}
	d.workerWg.Add(1)
	go d.worker()
	return d
}

// Notifier 返回当前关联的 Notifier 实例。
func (d *Dispatcher) Notifier() Notifier {
	return d.notifier
}

// Post 将通知消息提交到后台异步派发队列。
// 若队列已关闭，则直接忽略。
func (d *Dispatcher) Post(msg ipc.NotifyMsg) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.sendWg.Add(1)
	d.mu.Unlock()
	defer d.sendWg.Done()

	select {
	case d.ch <- msg:
	case <-d.done:
	}
}

// Close 优雅关闭派发队列，等待已排队的通知处理完毕后退出，并释放 Notifier 资源。
func (d *Dispatcher) Close() {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		close(d.done)
		d.mu.Unlock()

		d.sendWg.Wait()
		close(d.ch)
		d.workerWg.Wait()

		if c, ok := d.notifier.(io.Closer); ok {
			_ = c.Close()
		} else if c, ok := d.notifier.(interface{ Close() }); ok {
			c.Close()
		}
	})
}

func (d *Dispatcher) worker() {
	defer d.workerWg.Done()

	for msg := range d.ch {
		d.process(msg)
	}
}

func (d *Dispatcher) process(msg ipc.NotifyMsg) {
	// 1. 图标检查：若 msg.Icon != ""，使用 os.Stat(msg.Icon) 检查；
	// 若文件不存在、不可读或为目录，向 onError 派发非致命错误并置空 msg.Icon
	if msg.Icon != "" {
		fi, err := os.Stat(msg.Icon)
		if err != nil || fi.IsDir() {
			if d.onError != nil {
				d.onError(ipc.NewErrorMsg(
					ipc.ErrCodeResourceNotFound,
					"icon file not accessible: "+msg.Icon,
					false,
				))
			}
			msg.Icon = ""
		}
	}

	// 2. 超时兜底：若 msg.Timeout == nil，默认设为 5000ms；若传入 0 则表示常驻（不自动消失）
	if msg.Timeout == nil {
		msg.Timeout = ipc.IntPtr(DefaultTimeoutMs)
	}

	// 3. 调用 notifier.Show(msg) 发射通知
	if d.notifier != nil {
		if err := d.notifier.Show(msg); err != nil {
			fmt.Fprintf(os.Stderr, "warning: notification delivery failed: %v\n", err)
		}
	}

	// 4. 若 writer != nil，回发 ack 确认消息
	if d.writer != nil {
		_ = d.writer.Send(ipc.NewAckMsg("notify", msg.ID))
	}
}
