package ipc

// MessageType represents the type of an IPC message.
type MessageType = string

// OutgoingMessage represents any outgoing IPC message sent from host to parent.
type OutgoingMessage = any

const (
	// ProtocolVersion is the fixed protocol version (3) supported by this host.
	// v2 新增父进程 → 宿主的 setLocale 运行期语言切换消息；
	// v3 为 notify 新增可选 expireAfter 字段（Windows WinRT Toast 的 Action Center 过期时间）；
	// 旧版父进程省略新字段仍完全兼容（详见 docs/ipc-protocol.md）。
	ProtocolVersion = 3

	// MaxLineLength is the maximum allowed byte length for a single IPC line frame (64KB).
	MaxLineLength = 64 * 1024

	// DefaultQueueSize is the default channel buffer capacity for outbound messages.
	DefaultQueueSize = 256
)

// Message type constants for IPC messages.
const (
	TypeReady     MessageType = "ready"
	TypeClick     MessageType = "click"
	TypeNotify    MessageType = "notify"
	TypeUpdate    MessageType = "update"
	TypeSetLocale MessageType = "setLocale"
	TypeAck       MessageType = "ack"
	TypeShutdown  MessageType = "shutdown"
	TypeError     MessageType = "error"
)

// Standard error code constants.
const (
	ErrCodeConfigError      = "CONFIG_ERROR"
	ErrCodeInvalidJSON      = "INVALID_JSON"
	ErrCodeMessageTooLarge  = "MESSAGE_TOO_LARGE"
	ErrCodeUnknownType      = "UNKNOWN_TYPE"
	ErrCodeItemNotFound     = "ITEM_NOT_FOUND"
	ErrCodeResourceNotFound = "RESOURCE_NOT_FOUND"
	ErrCodeTrayInitFailed   = "TRAY_INIT_FAILED"
)

// ReadyMsg is sent by the host to declare readiness after config parsing and tray registration.
type ReadyMsg struct {
	Type     string `json:"type"`
	PID      int    `json:"pid"`
	Protocol int    `json:"protocol"`
}

// ClickMsg is sent by the host when a leaf business action menu item is clicked.
type ClickMsg struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Checked *bool  `json:"checked,omitempty"`
}

// UpdateMsg is sent by the parent process to update a menu item's properties in place.
type UpdateMsg struct {
	Type     string  `json:"type"`
	ID       string  `json:"id"`
	Text     *string `json:"text,omitempty"`
	Checked  *bool   `json:"checked,omitempty"`
	Disabled *bool   `json:"disabled,omitempty"`
}

// SetLocaleMsg is sent by the parent process to switch the tray UI language at
// runtime. The host re-resolves i18n texts with the requested locale and atomically
// replaces the native menu and tooltip; the process keeps running either way.
type SetLocaleMsg struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Locale string `json:"locale"`
}

// NotifyMsg is sent by the parent process to request a native system notification.
type NotifyMsg struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Icon        string `json:"icon,omitempty"`
	Urgency     string `json:"urgency,omitempty"`
	Timeout     *int   `json:"timeout,omitempty"`
	ExpireAfter *int   `json:"expireAfter,omitempty"`
}

// AckMsg is sent by the host to confirm receipt and dispatch of a request (e.g. notify).
type AckMsg struct {
	Type string `json:"type"`
	Ref  string `json:"ref"`
	ID   string `json:"id"`
}

// ShutdownMsg is sent by the parent process to request graceful host termination.
type ShutdownMsg struct {
	Type string `json:"type"`
}

// ErrorMsg is sent by the host to report errors.
type ErrorMsg struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Fatal   bool   `json:"fatal"`
}

// rawEnvelope is used internally to inspect the incoming message type for routing.
type rawEnvelope struct {
	Type string `json:"type"`
}

// NewReadyMsg creates a new ReadyMsg with the current protocol version (3).
func NewReadyMsg(pid int) ReadyMsg {
	return ReadyMsg{
		Type:     TypeReady,
		PID:      pid,
		Protocol: ProtocolVersion,
	}
}

// NewClickMsg creates a new ClickMsg for the given leaf action item ID.
func NewClickMsg(id string) ClickMsg {
	return ClickMsg{
		Type: TypeClick,
		ID:   id,
	}
}

// NewClickMsgWithChecked creates a new ClickMsg with a checked state.
func NewClickMsgWithChecked(id string, checked *bool) ClickMsg {
	return ClickMsg{
		Type:    TypeClick,
		ID:      id,
		Checked: checked,
	}
}

// NewUpdateMsg creates a new UpdateMsg.
func NewUpdateMsg(id string, text *string, checked *bool, disabled *bool) UpdateMsg {
	return UpdateMsg{
		Type:     TypeUpdate,
		ID:       id,
		Text:     text,
		Checked:  checked,
		Disabled: disabled,
	}
}

// NewSetLocaleMsg creates a new SetLocaleMsg requesting a runtime locale switch.
func NewSetLocaleMsg(id, locale string) SetLocaleMsg {
	return SetLocaleMsg{
		Type:   TypeSetLocale,
		ID:     id,
		Locale: locale,
	}
}

// NewAckMsg creates a new AckMsg confirming a request.
func NewAckMsg(ref, id string) AckMsg {
	return AckMsg{
		Type: TypeAck,
		Ref:  ref,
		ID:   id,
	}
}

// NewShutdownMsg creates a new ShutdownMsg.
func NewShutdownMsg() ShutdownMsg {
	return ShutdownMsg{
		Type: TypeShutdown,
	}
}

// NewErrorMsg creates a new ErrorMsg.
func NewErrorMsg(code, message string, fatal bool) ErrorMsg {
	return ErrorMsg{
		Type:    TypeError,
		Code:    code,
		Message: message,
		Fatal:   fatal,
	}
}

// IntPtr returns a pointer to the provided integer.
func IntPtr(v int) *int {
	return &v
}

// BoolPtr returns a pointer to the provided boolean.
func BoolPtr(v bool) *bool {
	return &v
}

// StringPtr returns a pointer to the provided string.
func StringPtr(v string) *string {
	return &v
}

// NewNotifyMsg creates a new NotifyMsg.
func NewNotifyMsg(id, title, body, icon, urgency string, timeout *int) NotifyMsg {
	return NotifyMsg{
		Type:    TypeNotify,
		ID:      id,
		Title:   title,
		Body:    body,
		Icon:    icon,
		Urgency: urgency,
		Timeout: timeout,
	}
}
