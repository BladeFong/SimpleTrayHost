package ipc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// Reader reads JSON Lines messages from an io.Reader (typically stdin),
// handling CRLF stripping, 64KB line length self-healing, and message routing.
type Reader struct {
	in          *bufio.Reader
	onUpdate    func(UpdateMsg)
	onNotify    func(NotifyMsg)
	onSetLocale func(SetLocaleMsg)
	onShutdown  func()
	onError     func(ErrorMsg)
	onEOF       func()
}

// NewReader creates a new Reader.
// Optional onEOF callback can be provided directly as a trailing argument or via SetOnEOF.
func NewReader(in io.Reader, onUpdate func(UpdateMsg), onNotify func(NotifyMsg), onShutdown func(), onError func(ErrorMsg), onEOF ...func()) *Reader {
	if in == nil {
		in = os.Stdin
	}
	r := &Reader{
		in:         bufio.NewReader(in),
		onUpdate:   onUpdate,
		onNotify:   onNotify,
		onShutdown: onShutdown,
		onError:    onError,
	}
	if len(onEOF) > 0 && onEOF[0] != nil {
		r.onEOF = onEOF[0]
	}
	return r
}

// SetOnEOF registers the callback to invoke when EOF or pipe closure is encountered.
func (r *Reader) SetOnEOF(onEOF func()) {
	r.onEOF = onEOF
}

// SetOnSetLocale registers the callback to invoke when a setLocale message arrives.
// 与 NewReader 的位置参数回调不同，setLocale 采用 setter 注册（沿用 SetOnEOF 模式），
// 既有调用方签名保持不变；必须在 Listen 启动之前调用。
func (r *Reader) SetOnSetLocale(onSetLocale func(SetLocaleMsg)) {
	r.onSetLocale = onSetLocale
}

// Listen starts synchronously reading and routing messages from the input stream.
// It returns nil on normal EOF or broken pipe after calling onEOF, or the error if unexpected.
func (r *Reader) Listen() error {
	var lineBuf bytes.Buffer
	lineOverflow := false

	for {
		chunk, isPrefix, err := r.in.ReadLine()
		if err != nil {
			if len(chunk) > 0 {
				if lineOverflow {
					r.dispatchError(ErrCodeMessageTooLarge, "message line exceeds limit of 64KB", false)
				} else if lineBuf.Len()+len(chunk) > MaxLineLength {
					r.dispatchError(ErrCodeMessageTooLarge, "message line exceeds limit of 64KB", false)
				} else {
					lineBuf.Write(chunk)
					r.processLine(lineBuf.Bytes())
				}
			} else if lineOverflow {
				r.dispatchError(ErrCodeMessageTooLarge, "message line exceeds limit of 64KB", false)
			}

			if isEOFOrPipeError(err) {
				if r.onEOF != nil {
					r.onEOF()
				}
				return nil
			}
			return err
		}

		if lineOverflow {
			if !isPrefix {
				lineOverflow = false
				r.dispatchError(ErrCodeMessageTooLarge, "message line exceeds limit of 64KB", false)
			}
			continue
		}

		if lineBuf.Len()+len(chunk) > MaxLineLength {
			lineOverflow = true
			lineBuf.Reset()
			if !isPrefix {
				lineOverflow = false
				r.dispatchError(ErrCodeMessageTooLarge, "message line exceeds limit of 64KB", false)
			}
			continue
		}

		lineBuf.Write(chunk)

		if !isPrefix {
			data := lineBuf.Bytes()
			r.processLine(data)
			lineBuf.Reset()
		}
	}
}

func (r *Reader) dispatchError(code, message string, fatal bool) {
	if r.onError != nil {
		r.onError(ErrorMsg{
			Type:    TypeError,
			Code:    code,
			Message: message,
			Fatal:   fatal,
		})
	}
}

func (r *Reader) processLine(data []byte) {
	data = bytes.TrimRight(data, "\r")
	if len(bytes.TrimSpace(data)) == 0 {
		return
	}

	var env rawEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		r.dispatchError(ErrCodeInvalidJSON, fmt.Sprintf("invalid JSON: %v", err), false)
		return
	}

	switch env.Type {
	case TypeUpdate:
		var msg UpdateMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			r.dispatchError(ErrCodeInvalidJSON, fmt.Sprintf("invalid update message: %v", err), false)
			return
		}
		if strings.TrimSpace(msg.ID) == "" {
			r.dispatchError(ErrCodeInvalidJSON, "update message id is required", false)
			return
		}
		if r.onUpdate != nil {
			r.onUpdate(msg)
		}
	case TypeNotify:
		var msg NotifyMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			r.dispatchError(ErrCodeInvalidJSON, fmt.Sprintf("invalid notify message: %v", err), false)
			return
		}
		if strings.TrimSpace(msg.ID) == "" {
			r.dispatchError(ErrCodeInvalidJSON, "notify message missing id", false)
			return
		}
		if strings.TrimSpace(msg.Title) == "" || strings.TrimSpace(msg.Body) == "" {
			r.dispatchError(ErrCodeInvalidJSON, "notify requires non-empty title and body", false)
			return
		}
		if msg.Timeout != nil {
			if *msg.Timeout < 0 {
				r.dispatchError(ErrCodeInvalidJSON, "notify timeout cannot be negative", false)
				return
			}
			// 上界统一在协议边界拦截（与下界对称）：Timeout 为 *int（64 位平台可达 64 位），
			// 而 D-Bus expire_timeout 为 int32；平台实现无需各自再防转换截断（大正数回绕为负）。
			if *msg.Timeout > math.MaxInt32 {
				r.dispatchError(ErrCodeInvalidJSON,
					"notify timeout exceeds maximum (2147483647 ms)", false)
				return
			}
		}
		if msg.ExpireAfter != nil {
			if *msg.ExpireAfter < 0 {
				r.dispatchError(ErrCodeInvalidJSON, "notify expireAfter cannot be negative", false)
				return
			}
			// 与 timeout 保持同一上限，避免平台侧转换为 32 位毫秒时截断。
			if *msg.ExpireAfter > math.MaxInt32 {
				r.dispatchError(ErrCodeInvalidJSON,
					"notify expireAfter exceeds maximum (2147483647 ms)", false)
				return
			}
		}
		if r.onNotify != nil {
			r.onNotify(msg)
		}
	case TypeSetLocale:
		var msg SetLocaleMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			r.dispatchError(ErrCodeInvalidJSON, fmt.Sprintf("invalid setLocale message: %v", err), false)
			return
		}
		if strings.TrimSpace(msg.ID) == "" {
			r.dispatchError(ErrCodeInvalidJSON, "setLocale message id is required", false)
			return
		}
		if strings.TrimSpace(msg.Locale) == "" {
			r.dispatchError(ErrCodeInvalidJSON, "setLocale message locale is required", false)
			return
		}
		if r.onSetLocale != nil {
			r.onSetLocale(msg)
		}
	case TypeShutdown:
		if r.onShutdown != nil {
			r.onShutdown()
		}
	default:
		r.dispatchError(ErrCodeUnknownType, fmt.Sprintf("unknown message type: %q", env.Type), false)
	}
}

func isEOFOrPipeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "broken pipe") || strings.Contains(errStr, "closed")
}
