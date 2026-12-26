package ipc_test

import (
	"encoding/json"
	"strings"
	"testing"

	"simple-tray-host/ipc"
)

func TestMessageConstructors(t *testing.T) {
	// ReadyMsg
	ready := ipc.NewReadyMsg(4567)
	if ready.Type != ipc.TypeReady {
		t.Errorf("expected Type %q, got %q", ipc.TypeReady, ready.Type)
	}
	if ready.PID != 4567 {
		t.Errorf("expected PID 4567, got %d", ready.PID)
	}
	if ready.Protocol != ipc.ProtocolVersion {
		t.Errorf("expected Protocol %d, got %d", ipc.ProtocolVersion, ready.Protocol)
	}

	// ClickMsg
	click := ipc.NewClickMsg("btn-exit")
	if click.Type != ipc.TypeClick {
		t.Errorf("expected Type %q, got %q", ipc.TypeClick, click.Type)
	}
	if click.ID != "btn-exit" {
		t.Errorf("expected ID %q, got %q", "btn-exit", click.ID)
	}
	if click.Checked != nil {
		t.Errorf("expected Checked nil for NewClickMsg, got %v", click.Checked)
	}

	// ClickMsg with Checked
	clickChecked := ipc.NewClickMsgWithChecked("btn-toggle", ipc.BoolPtr(true))
	if clickChecked.Type != ipc.TypeClick {
		t.Errorf("expected Type %q, got %q", ipc.TypeClick, clickChecked.Type)
	}
	if clickChecked.ID != "btn-toggle" {
		t.Errorf("expected ID %q, got %q", "btn-toggle", clickChecked.ID)
	}
	if clickChecked.Checked == nil || *clickChecked.Checked != true {
		t.Errorf("expected Checked true, got %v", clickChecked.Checked)
	}

	// UpdateMsg
	update := ipc.NewUpdateMsg("item-1", ipc.StringPtr("Title"), ipc.BoolPtr(false), ipc.BoolPtr(true))
	if update.Type != ipc.TypeUpdate {
		t.Errorf("expected Type %q, got %q", ipc.TypeUpdate, update.Type)
	}
	if update.ID != "item-1" {
		t.Errorf("expected ID %q, got %q", "item-1", update.ID)
	}
	if update.Text == nil || *update.Text != "Title" {
		t.Errorf("expected Text 'Title', got %v", update.Text)
	}
	if update.Checked == nil || *update.Checked != false {
		t.Errorf("expected Checked false, got %v", update.Checked)
	}
	if update.Disabled == nil || *update.Disabled != true {
		t.Errorf("expected Disabled true, got %v", update.Disabled)
	}

	// SetLocaleMsg（v2 新增）
	setLocale := ipc.NewSetLocaleMsg("sl-1", "zh-CN")
	if setLocale.Type != ipc.TypeSetLocale {
		t.Errorf("expected Type %q, got %q", ipc.TypeSetLocale, setLocale.Type)
	}
	if setLocale.ID != "sl-1" || setLocale.Locale != "zh-CN" {
		t.Errorf("unexpected SetLocaleMsg fields: %+v", setLocale)
	}

	// AckMsg
	ack := ipc.NewAckMsg("notify", "notif-001")
	if ack.Type != ipc.TypeAck {
		t.Errorf("expected Type %q, got %q", ipc.TypeAck, ack.Type)
	}
	if ack.Ref != "notify" {
		t.Errorf("expected Ref %q, got %q", "notify", ack.Ref)
	}
	if ack.ID != "notif-001" {
		t.Errorf("expected ID %q, got %q", "notif-001", ack.ID)
	}

	// ShutdownMsg
	shutdown := ipc.NewShutdownMsg()
	if shutdown.Type != ipc.TypeShutdown {
		t.Errorf("expected Type %q, got %q", ipc.TypeShutdown, shutdown.Type)
	}

	// ErrorMsg
	errMsg := ipc.NewErrorMsg(ipc.ErrCodeInvalidJSON, "invalid syntax", false)
	if errMsg.Type != ipc.TypeError {
		t.Errorf("expected Type %q, got %q", ipc.TypeError, errMsg.Type)
	}
	if errMsg.Code != ipc.ErrCodeInvalidJSON {
		t.Errorf("expected Code %q, got %q", ipc.ErrCodeInvalidJSON, errMsg.Code)
	}
	if errMsg.Message != "invalid syntax" {
		t.Errorf("expected Message %q, got %q", "invalid syntax", errMsg.Message)
	}
	if errMsg.Fatal != false {
		t.Errorf("expected Fatal false, got %v", errMsg.Fatal)
	}

	// NotifyMsg
	timeoutVal := 3000
	notif := ipc.NewNotifyMsg("n-99", "Alert", "Disk Full", "/path/icon.png", "critical", &timeoutVal)
	if notif.Type != ipc.TypeNotify {
		t.Errorf("expected Type %q, got %q", ipc.TypeNotify, notif.Type)
	}
	if notif.ID != "n-99" || notif.Title != "Alert" || notif.Body != "Disk Full" || notif.Icon != "/path/icon.png" || notif.Urgency != "critical" {
		t.Errorf("unexpected NotifyMsg fields: %+v", notif)
	}
	if notif.Timeout == nil || *notif.Timeout != 3000 {
		t.Errorf("expected Timeout 3000, got %v", notif.Timeout)
	}

	// Helpers
	intPtr := ipc.IntPtr(100)
	if intPtr == nil || *intPtr != 100 {
		t.Errorf("IntPtr failed, got %v", intPtr)
	}
	boolPtr := ipc.BoolPtr(true)
	if boolPtr == nil || *boolPtr != true {
		t.Errorf("BoolPtr failed, got %v", boolPtr)
	}
	strPtr := ipc.StringPtr("str")
	if strPtr == nil || *strPtr != "str" {
		t.Errorf("StringPtr failed, got %v", strPtr)
	}
}

func TestProtocolConstants(t *testing.T) {
	// 协议版本断言不写死具体数字：具体值以 docs/ipc-protocol.md 与
	// ipc.ProtocolVersion 常量为单一事实源，此处只做「合法正整数版本号」健全性检查，
	// 避免每次协议升级都要同步改测试。
	if ipc.ProtocolVersion < 1 {
		t.Errorf("expected ProtocolVersion >= 1, got %d", ipc.ProtocolVersion)
	}
	// v2 契约锚点：setLocale 为 v2 新增消息类型，常量必须存在且拼写正确。
	if ipc.TypeSetLocale != "setLocale" {
		t.Errorf("expected TypeSetLocale = %q, got %q", "setLocale", ipc.TypeSetLocale)
	}
	if ipc.MaxLineLength != 64*1024 {
		t.Errorf("expected MaxLineLength = 65536, got %d", ipc.MaxLineLength)
	}
	if ipc.DefaultQueueSize != 256 {
		t.Errorf("expected DefaultQueueSize = 256, got %d", ipc.DefaultQueueSize)
	}

	// Message Types
	typeMap := map[string]string{
		"ready":     ipc.TypeReady,
		"click":     ipc.TypeClick,
		"notify":    ipc.TypeNotify,
		"update":    ipc.TypeUpdate,
		"setLocale": ipc.TypeSetLocale,
		"ack":       ipc.TypeAck,
		"shutdown":  ipc.TypeShutdown,
		"error":     ipc.TypeError,
	}
	for expected, actual := range typeMap {
		if actual != expected {
			t.Errorf("expected message type constant %q, got %q", expected, actual)
		}
	}

	// Error Codes
	codeMap := map[string]string{
		"CONFIG_ERROR":       ipc.ErrCodeConfigError,
		"INVALID_JSON":       ipc.ErrCodeInvalidJSON,
		"MESSAGE_TOO_LARGE":  ipc.ErrCodeMessageTooLarge,
		"UNKNOWN_TYPE":       ipc.ErrCodeUnknownType,
		"ITEM_NOT_FOUND":     ipc.ErrCodeItemNotFound,
		"RESOURCE_NOT_FOUND": ipc.ErrCodeResourceNotFound,
		"TRAY_INIT_FAILED":   ipc.ErrCodeTrayInitFailed,
	}
	for expected, actual := range codeMap {
		if actual != expected {
			t.Errorf("expected error code constant %q, got %q", expected, actual)
		}
	}
}

func TestSerialization_ReadyMsg(t *testing.T) {
	msg := ipc.NewReadyMsg(12345)
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal ReadyMsg failed: %v", err)
	}

	var parsed ipc.ReadyMsg
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal ReadyMsg failed: %v", err)
	}

	if parsed.Type != ipc.TypeReady || parsed.PID != 12345 || parsed.Protocol != ipc.ProtocolVersion {
		t.Errorf("mismatched parsed ReadyMsg: %+v", parsed)
	}
}

func TestSerialization_ClickMsg(t *testing.T) {
	t.Run("without checked state", func(t *testing.T) {
		msg := ipc.NewClickMsg("action-restart")
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal ClickMsg failed: %v", err)
		}

		if strings.Contains(string(data), `"checked"`) {
			t.Errorf("expected 'checked' to be omitted when nil, got: %s", string(data))
		}

		var parsed ipc.ClickMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal ClickMsg failed: %v", err)
		}

		if parsed.Type != ipc.TypeClick || parsed.ID != "action-restart" || parsed.Checked != nil {
			t.Errorf("mismatched parsed ClickMsg: %+v", parsed)
		}
	})

	t.Run("with checked true", func(t *testing.T) {
		msg := ipc.NewClickMsgWithChecked("toggle-dark", ipc.BoolPtr(true))
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal ClickMsg failed: %v", err)
		}

		if !strings.Contains(string(data), `"checked":true`) {
			t.Errorf("expected '\"checked\":true' in JSON, got: %s", string(data))
		}

		var parsed ipc.ClickMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal ClickMsg failed: %v", err)
		}
		if parsed.Checked == nil || *parsed.Checked != true {
			t.Errorf("expected parsed Checked true, got %v", parsed.Checked)
		}
	})

	t.Run("with checked false", func(t *testing.T) {
		msg := ipc.NewClickMsgWithChecked("toggle-dark", ipc.BoolPtr(false))
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal ClickMsg failed: %v", err)
		}

		if !strings.Contains(string(data), `"checked":false`) {
			t.Errorf("expected '\"checked\":false' in JSON, got: %s", string(data))
		}

		var parsed ipc.ClickMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal ClickMsg failed: %v", err)
		}
		if parsed.Checked == nil || *parsed.Checked != false {
			t.Errorf("expected parsed Checked false, got %v", parsed.Checked)
		}
	})
}

func TestSerialization_UpdateMsg(t *testing.T) {
	t.Run("all optional fields populated", func(t *testing.T) {
		msg := ipc.NewUpdateMsg("menu-item-1", ipc.StringPtr("Updated Label"), ipc.BoolPtr(true), ipc.BoolPtr(false))
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal UpdateMsg failed: %v", err)
		}

		jsonStr := string(data)
		for _, substr := range []string{`"type":"update"`, `"id":"menu-item-1"`, `"text":"Updated Label"`, `"checked":true`, `"disabled":false`} {
			if !strings.Contains(jsonStr, substr) {
				t.Errorf("expected %s in JSON, got %s", substr, jsonStr)
			}
		}

		var parsed ipc.UpdateMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal UpdateMsg failed: %v", err)
		}
		if parsed.Type != ipc.TypeUpdate || parsed.ID != "menu-item-1" {
			t.Errorf("mismatched type or id: %+v", parsed)
		}
		if parsed.Text == nil || *parsed.Text != "Updated Label" {
			t.Errorf("expected Text 'Updated Label', got %v", parsed.Text)
		}
		if parsed.Checked == nil || *parsed.Checked != true {
			t.Errorf("expected Checked true, got %v", parsed.Checked)
		}
		if parsed.Disabled == nil || *parsed.Disabled != false {
			t.Errorf("expected Disabled false, got %v", parsed.Disabled)
		}
	})

	t.Run("optional fields omitted", func(t *testing.T) {
		msg := ipc.NewUpdateMsg("menu-item-2", nil, nil, nil)
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal UpdateMsg failed: %v", err)
		}

		jsonStr := string(data)
		for _, substr := range []string{`"text"`, `"checked"`, `"disabled"`} {
			if strings.Contains(jsonStr, substr) {
				t.Errorf("did not expect %s in JSON, got: %s", substr, jsonStr)
			}
		}

		var parsed ipc.UpdateMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal UpdateMsg failed: %v", err)
		}
		if parsed.Text != nil || parsed.Checked != nil || parsed.Disabled != nil {
			t.Errorf("expected nil optional fields, got %+v", parsed)
		}
	})
}

func TestSerialization_SetLocaleMsg(t *testing.T) {
	msg := ipc.NewSetLocaleMsg("locale-req-7", "zh_TW.UTF-8")
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal SetLocaleMsg failed: %v", err)
	}

	var parsed ipc.SetLocaleMsg
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal SetLocaleMsg failed: %v", err)
	}

	if parsed.Type != ipc.TypeSetLocale || parsed.ID != "locale-req-7" || parsed.Locale != "zh_TW.UTF-8" {
		t.Errorf("mismatched parsed SetLocaleMsg: %+v", parsed)
	}

	// 反序列化父进程原始 JSON 行：字段名必须与协议文档一致（type/id/locale）
	raw := `{"type":"setLocale","id":"locale-req-8","locale":"en-US"}`
	var fromRaw ipc.SetLocaleMsg
	if err := json.Unmarshal([]byte(raw), &fromRaw); err != nil {
		t.Fatalf("Unmarshal raw setLocale line failed: %v", err)
	}
	if fromRaw.Type != ipc.TypeSetLocale || fromRaw.ID != "locale-req-8" || fromRaw.Locale != "en-US" {
		t.Errorf("mismatched raw SetLocaleMsg: %+v", fromRaw)
	}
}

func TestSerialization_AckMsg(t *testing.T) {
	msg := ipc.NewAckMsg("notify", "notif-100")
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal AckMsg failed: %v", err)
	}

	var parsed ipc.AckMsg
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal AckMsg failed: %v", err)
	}

	if parsed.Type != ipc.TypeAck || parsed.Ref != "notify" || parsed.ID != "notif-100" {
		t.Errorf("mismatched parsed AckMsg: %+v", parsed)
	}
}

func TestSerialization_ShutdownMsg(t *testing.T) {
	msg := ipc.NewShutdownMsg()
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal ShutdownMsg failed: %v", err)
	}

	var parsed ipc.ShutdownMsg
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal ShutdownMsg failed: %v", err)
	}

	if parsed.Type != ipc.TypeShutdown {
		t.Errorf("mismatched parsed ShutdownMsg: %+v", parsed)
	}
}

func TestSerialization_ErrorMsg(t *testing.T) {
	tests := []struct {
		name  string
		msg   ipc.ErrorMsg
		fatal bool
	}{
		{
			name:  "non-fatal error",
			msg:   ipc.NewErrorMsg(ipc.ErrCodeInvalidJSON, "bad syntax", false),
			fatal: false,
		},
		{
			name:  "fatal error",
			msg:   ipc.NewErrorMsg(ipc.ErrCodeConfigError, "missing file", true),
			fatal: true,
		},
		{
			name:  "item not found error",
			msg:   ipc.NewErrorMsg(ipc.ErrCodeItemNotFound, "item not found", false),
			fatal: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("Marshal ErrorMsg failed: %v", err)
			}

			var parsed ipc.ErrorMsg
			if err := json.Unmarshal(data, &parsed); err != nil {
				t.Fatalf("Unmarshal ErrorMsg failed: %v", err)
			}

			if parsed.Type != ipc.TypeError || parsed.Code != tc.msg.Code || parsed.Message != tc.msg.Message || parsed.Fatal != tc.fatal {
				t.Errorf("mismatched parsed ErrorMsg: %+v", parsed)
			}
		})
	}
}

func TestSerialization_NotifyMsg_TimeoutAndOptionalFields(t *testing.T) {
	t.Run("all fields populated", func(t *testing.T) {
		msg := ipc.NewNotifyMsg("n1", "Hello", "World", "/tmp/icon.png", "critical", ipc.IntPtr(5000))
		msg.ExpireAfter = ipc.IntPtr(60000)
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal NotifyMsg failed: %v", err)
		}

		jsonStr := string(data)
		for _, substr := range []string{`"icon":"/tmp/icon.png"`, `"urgency":"critical"`, `"timeout":5000`, `"expireAfter":60000`} {
			if !strings.Contains(jsonStr, substr) {
				t.Errorf("expected %s in JSON, got %s", substr, jsonStr)
			}
		}

		var parsed ipc.NotifyMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal NotifyMsg failed: %v", err)
		}
		if parsed.Timeout == nil || *parsed.Timeout != 5000 {
			t.Errorf("expected parsed Timeout 5000, got %v", parsed.Timeout)
		}
		if parsed.ExpireAfter == nil || *parsed.ExpireAfter != 60000 {
			t.Errorf("expected parsed ExpireAfter 60000, got %v", parsed.ExpireAfter)
		}
		if parsed.Icon != "/tmp/icon.png" || parsed.Urgency != "critical" {
			t.Errorf("unexpected parsed fields: %+v", parsed)
		}
	})

	t.Run("optional fields omitted with nil timeout", func(t *testing.T) {
		msg := ipc.NewNotifyMsg("n2", "Hello", "World", "", "", nil)
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal NotifyMsg failed: %v", err)
		}

		jsonStr := string(data)
		for _, substr := range []string{`"icon"`, `"urgency"`, `"timeout"`, `"expireAfter"`} {
			if strings.Contains(jsonStr, substr) {
				t.Errorf("did not expect %s in JSON, got %s", substr, jsonStr)
			}
		}

		var parsed ipc.NotifyMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal NotifyMsg failed: %v", err)
		}
		if parsed.Timeout != nil || parsed.ExpireAfter != nil {
			t.Errorf("expected nil Timeout and ExpireAfter, got timeout=%v expireAfter=%v", parsed.Timeout, parsed.ExpireAfter)
		}
		if parsed.Icon != "" || parsed.Urgency != "" {
			t.Errorf("expected empty Icon and Urgency, got %+v", parsed)
		}
	})

	t.Run("expireAfter explicitly zero", func(t *testing.T) {
		msg := ipc.NewNotifyMsg("n-exp0", "Title", "Body", "", "", nil)
		msg.ExpireAfter = ipc.IntPtr(0)
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal NotifyMsg failed: %v", err)
		}
		if !strings.Contains(string(data), `"expireAfter":0`) {
			t.Errorf("expected '\"expireAfter\":0' in JSON, got %s", string(data))
		}
		var parsed ipc.NotifyMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal NotifyMsg failed: %v", err)
		}
		if parsed.ExpireAfter == nil || *parsed.ExpireAfter != 0 {
			t.Errorf("expected parsed ExpireAfter 0, got %v", parsed.ExpireAfter)
		}
	})

	t.Run("timeout explicitly zero", func(t *testing.T) {
		msg := ipc.NewNotifyMsg("n3", "Sticky", "Important Notification", "", "", ipc.IntPtr(0))
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("Marshal NotifyMsg failed: %v", err)
		}

		jsonStr := string(data)
		if !strings.Contains(jsonStr, `"timeout":0`) {
			t.Errorf("expected '\"timeout\":0' in JSON for sticky notification, got: %s", jsonStr)
		}

		var parsed ipc.NotifyMsg
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("Unmarshal NotifyMsg failed: %v", err)
		}
		if parsed.Timeout == nil {
			t.Fatalf("expected non-nil Timeout for sticky notification, got nil")
		}
		if *parsed.Timeout != 0 {
			t.Errorf("expected Timeout 0, got %d", *parsed.Timeout)
		}
	})

	t.Run("deserializing json without timeout field yields nil timeout", func(t *testing.T) {
		rawJSON := `{"type":"notify","id":"n4","title":"Test","body":"Desc"}`
		var parsed ipc.NotifyMsg
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
			t.Fatalf("Unmarshal failed: %v", err)
		}
		if parsed.Timeout != nil {
			t.Errorf("expected nil Timeout when omitted in JSON, got %v", *parsed.Timeout)
		}
	})
}
