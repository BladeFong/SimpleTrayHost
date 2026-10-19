package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"simple-tray-host/ipc"
)

var binaryPath string

const validConfigJSON = `{
  "icon": "icons/icon.png",
  "tooltip": "Integration Test Host",
  "menu": [
    {
      "id": "action-item",
      "text": "Open Console"
    },
    {
      "text": null
    },
    {
      "id": "auto-start",
      "text": "Auto Start",
      "checked": true
    },
    {
      "id": "exit-app",
      "text": "Exit"
    }
  ]
}`

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "simple-tray-host-test-*")
	if err != nil {
		log.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	binaryPath = filepath.Join(tmpDir, "simple-tray-host")
	if runtime.GOOS == "windows" {
		binaryPath += ".exe"
	}

	cmd := exec.Command("go", "build", "-o", binaryPath, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Fatalf("failed to build simple-tray-host binary: %v\n%s", err, string(out))
	}

	code := m.Run()
	os.Exit(code)
}

type testProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *bytes.Buffer
	lines  chan string
	errs   chan error
}

func startTestHost(t *testing.T, args ...string) *testProcess {
	t.Helper()
	cmd := exec.Command(binaryPath, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("failed to create stdin pipe: %v", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("failed to create stdout pipe: %v", err)
	}
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start binary: %v", err)
	}

	tp := &testProcess{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReader(stdoutPipe),
		stderr: stderr,
		lines:  make(chan string, 100),
		errs:   make(chan error, 1),
	}

	t.Cleanup(func() {
		if tp.cmd.Process != nil {
			_ = tp.stdin.Close()
			_ = tp.cmd.Process.Kill()
		}
	})

	go func() {
		for {
			line, err := tp.stdout.ReadString('\n')
			if len(line) > 0 {
				trimmed := strings.TrimRight(line, "\r\n")
				if trimmed != "" {
					tp.lines <- trimmed
				}
			}
			if err != nil {
				tp.errs <- err
				close(tp.lines)
				return
			}
		}
	}()

	return tp
}

func (tp *testProcess) readLine(t *testing.T, timeout time.Duration) (string, error) {
	t.Helper()
	select {
	case line, ok := <-tp.lines:
		if !ok {
			return "", io.EOF
		}
		return line, nil
	case err := <-tp.errs:
		return "", err
	case <-time.After(timeout):
		return "", fmt.Errorf("timed out waiting for stdout line after %v", timeout)
	}
}

func (tp *testProcess) writeLine(t *testing.T, s string) {
	t.Helper()
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if _, err := tp.stdin.Write([]byte(s)); err != nil {
		t.Fatalf("failed to write to stdin: %v", err)
	}
}

func (tp *testProcess) waitExit(t *testing.T, timeout time.Duration) int {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		done <- tp.cmd.Wait()
	}()

	select {
	case err := <-done:
		if err == nil {
			return 0
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		t.Fatalf("process exited with unexpected error: %v", err)
		return -1
	case <-time.After(timeout):
		_ = tp.cmd.Process.Kill()
		t.Fatalf("timed out waiting for process to exit after %v", timeout)
		return -1
	}
}

func createTempConfigFile(t *testing.T, content string) string {
	t.Helper()
	tmpFile, err := os.CreateTemp(t.TempDir(), "config-*.json")
	if err != nil {
		t.Fatalf("failed to create temp config: %v", err)
	}
	if _, err := tmpFile.WriteString(content); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	if err := tmpFile.Close(); err != nil {
		t.Fatalf("failed to close temp config: %v", err)
	}
	return tmpFile.Name()
}

func TestIntegration_Lifecycle_FullFlow(t *testing.T) {
	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 1. 验证 ready 握手消息
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v, stderr: %s", err, tp.stderr.String())
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatalf("failed to parse ready message %q: %v", line, err)
	}
	if ready.Type != ipc.TypeReady {
		t.Fatalf("expected ready type, got %q", ready.Type)
	}
	if ready.Protocol != ipc.ProtocolVersion {
		t.Errorf("expected protocol %d, got %d", ipc.ProtocolVersion, ready.Protocol)
	}
	if ready.PID <= 0 {
		t.Errorf("expected pid > 0, got %d", ready.PID)
	}

	// 2. 注入 notify 指令并断言 ack 回发
	notifyMsg := ipc.NotifyMsg{
		Type:    ipc.TypeNotify,
		ID:      "test-notif-1",
		Title:   "Test Notification",
		Body:    "Testing notification body",
		Urgency: "normal",
	}
	notifyBytes, _ := json.Marshal(notifyMsg)
	tp.writeLine(t, string(notifyBytes))

	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ack for notify: %v", err)
	}
	var notifyAck ipc.AckMsg
	if err := json.Unmarshal([]byte(line), &notifyAck); err != nil {
		t.Fatalf("failed to parse notify ack %q: %v", line, err)
	}
	if notifyAck.Type != ipc.TypeAck || notifyAck.Ref != ipc.TypeNotify || notifyAck.ID != "test-notif-1" {
		t.Errorf("unexpected notify ack: %+v", notifyAck)
	}

	// 3. 注入 update 指令并断言 ack 回发
	newChecked := false
	newText := "Auto Start (Disabled)"
	updateMsg := ipc.UpdateMsg{
		Type:    ipc.TypeUpdate,
		ID:      "auto-start",
		Text:    &newText,
		Checked: &newChecked,
	}
	updateBytes, _ := json.Marshal(updateMsg)
	tp.writeLine(t, string(updateBytes))

	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ack for update: %v", err)
	}
	var updateAck ipc.AckMsg
	if err := json.Unmarshal([]byte(line), &updateAck); err != nil {
		t.Fatalf("failed to parse update ack %q: %v", line, err)
	}
	if updateAck.Type != ipc.TypeAck || updateAck.Ref != ipc.TypeUpdate || updateAck.ID != "auto-start" {
		t.Errorf("unexpected update ack: %+v", updateAck)
	}

	// 4. 注入 shutdown 指令并断言子进程退出码为 0
	shutdownMsg := ipc.ShutdownMsg{Type: ipc.TypeShutdown}
	shutdownBytes, _ := json.Marshal(shutdownMsg)
	tp.writeLine(t, string(shutdownBytes))

	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

func TestIntegration_Lifecycle_StdinEOF(t *testing.T) {
	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 等待 ready 握手
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v", err)
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}

	// 直接关闭 stdin（模拟父进程死亡或管道断开）
	if err := tp.stdin.Close(); err != nil {
		t.Fatalf("failed to close stdin: %v", err)
	}

	// 断言宿主快速自杀退出码为 0
	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0 on stdin EOF, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

func TestIntegration_Lifecycle_SignalTermination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skipping POSIX signal termination test on windows")
	}

	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 等待 ready 握手
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v", err)
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}

	// 发送 SIGTERM 信号
	if err := tp.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("failed to send SIGTERM: %v", err)
	}

	// 断言通过信号触发 guard.Exit(0)
	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0 on SIGTERM, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

func TestIntegration_ConfigErrors(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		configFile string
		configData string
	}{
		{
			name: "missing_config_param",
			args: []string{},
		},
		{
			name: "blank_config_param",
			args: []string{"--config", "   "},
		},
		{
			name: "nonexistent_config_file",
			args: []string{"--config", filepath.Join(t.TempDir(), "not_found.json")},
		},
		{
			name:       "malformed_json_config",
			configData: `{ "tooltip": "unclosed json`,
		},
		{
			name:       "semantic_validation_missing_tooltip",
			configData: `{ "menu": [{"text": "Item"}] }`,
		},
		{
			name:       "semantic_validation_invalid_url",
			configData: `{ "tooltip": "Test", "menu": [{"text": "Bad", "url": "ftp://example.com"}] }`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var args []string
			if tt.configData != "" {
				cfgPath := createTempConfigFile(t, tt.configData)
				args = []string{"--config", cfgPath}
			} else {
				args = tt.args
			}

			cmd := exec.Command(binaryPath, args...)
			stdout := &bytes.Buffer{}
			stderr := &bytes.Buffer{}
			cmd.Stdout = stdout
			cmd.Stderr = stderr

			err := cmd.Run()
			if err == nil {
				t.Fatalf("expected non-zero exit code, got success")
			}
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("expected *exec.ExitError, got %v", err)
			}
			if exitErr.ExitCode() != 1 {
				t.Errorf("expected exit code 1, got %d", exitErr.ExitCode())
			}

			// 断言 stdout 输出 fatal CONFIG_ERROR
			trimmedStdout := strings.TrimSpace(stdout.String())
			var errMsg ipc.ErrorMsg
			if err := json.Unmarshal([]byte(trimmedStdout), &errMsg); err != nil {
				t.Fatalf("failed to parse error output %q: %v", trimmedStdout, err)
			}
			if errMsg.Type != ipc.TypeError {
				t.Errorf("expected error type, got %q", errMsg.Type)
			}
			if errMsg.Code != ipc.ErrCodeConfigError {
				t.Errorf("expected error code %q, got %q", ipc.ErrCodeConfigError, errMsg.Code)
			}
			if !errMsg.Fatal {
				t.Errorf("expected fatal to be true")
			}
		})
	}
}

func TestIntegration_IPCErrors(t *testing.T) {
	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 等待 ready 握手
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v", err)
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}

	// 1. 发送无效 JSON，断言非致命 INVALID_JSON 错误
	tp.writeLine(t, "invalid json string")
	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read error response: %v", err)
	}
	var invalidJSONErr ipc.ErrorMsg
	if err := json.Unmarshal([]byte(line), &invalidJSONErr); err != nil {
		t.Fatalf("failed to parse error json %q: %v", line, err)
	}
	if invalidJSONErr.Code != ipc.ErrCodeInvalidJSON || invalidJSONErr.Fatal {
		t.Errorf("expected non-fatal INVALID_JSON error, got %+v", invalidJSONErr)
	}

	// 2. 发送未知菜单项 update，断言非致命 ITEM_NOT_FOUND 错误
	updateNonexistent := ipc.UpdateMsg{
		Type: ipc.TypeUpdate,
		ID:   "nonexistent-id-999",
	}
	updateBytes, _ := json.Marshal(updateNonexistent)
	tp.writeLine(t, string(updateBytes))

	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read error response: %v", err)
	}
	var notFoundErr ipc.ErrorMsg
	if err := json.Unmarshal([]byte(line), &notFoundErr); err != nil {
		t.Fatalf("failed to parse error json %q: %v", line, err)
	}
	if notFoundErr.Code != ipc.ErrCodeItemNotFound || notFoundErr.Fatal {
		t.Errorf("expected non-fatal ITEM_NOT_FOUND error, got %+v", notFoundErr)
	}

	// 3. 发送包含无效大图标的通知，断言先收到 RESOURCE_NOT_FOUND，随后收到 ack
	badIconNotify := ipc.NotifyMsg{
		Type:  ipc.TypeNotify,
		ID:    "notif-bad-icon",
		Title: "Notification",
		Body:  "Message",
		Icon:  filepath.Join(t.TempDir(), "nonexistent_icon.png"),
	}
	notifyBytes, _ := json.Marshal(badIconNotify)
	tp.writeLine(t, string(notifyBytes))

	// 第一条消息应为 RESOURCE_NOT_FOUND 错误
	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read error response: %v", err)
	}
	var resNotFoundErr ipc.ErrorMsg
	if err := json.Unmarshal([]byte(line), &resNotFoundErr); err != nil {
		t.Fatalf("failed to parse error json %q: %v", line, err)
	}
	if resNotFoundErr.Code != ipc.ErrCodeResourceNotFound || resNotFoundErr.Fatal {
		t.Errorf("expected non-fatal RESOURCE_NOT_FOUND, got %+v", resNotFoundErr)
	}

	// 第二条消息应为 ack 回执
	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read notify ack: %v", err)
	}
	var notifyAck ipc.AckMsg
	if err := json.Unmarshal([]byte(line), &notifyAck); err != nil {
		t.Fatalf("failed to parse notify ack %q: %v", line, err)
	}
	if notifyAck.Type != ipc.TypeAck || notifyAck.Ref != ipc.TypeNotify || notifyAck.ID != "notif-bad-icon" {
		t.Errorf("expected ack for notif-bad-icon, got %+v", notifyAck)
	}

	// 4. 发送未知类型消息，断言 UNKNOWN_TYPE 错误
	tp.writeLine(t, `{"type":"unknown_custom_command"}`)
	line, err = tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read error response: %v", err)
	}
	var unknownTypeErr ipc.ErrorMsg
	if err := json.Unmarshal([]byte(line), &unknownTypeErr); err != nil {
		t.Fatalf("failed to parse error json %q: %v", line, err)
	}
	if unknownTypeErr.Code != ipc.ErrCodeUnknownType || unknownTypeErr.Fatal {
		t.Errorf("expected non-fatal UNKNOWN_TYPE, got %+v", unknownTypeErr)
	}

	// 退出
	tp.writeLine(t, `{"type":"shutdown"}`)
	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d", exitCode)
	}
}

func TestIntegration_IconSoftDegradation(t *testing.T) {
	t.Run("missing_icon_file", func(t *testing.T) {
		nonexistentIcon := filepath.Join(t.TempDir(), "missing_icon.png")
		cfgData := fmt.Sprintf(`{
  "icon": %q,
  "tooltip": "Degradation Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`, nonexistentIcon)

		cfgFile := createTempConfigFile(t, cfgData)
		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if !strings.Contains(stderrStr, "warning: failed to read tray icon") {
			t.Errorf("expected icon read warning in stderr, got: %s", stderrStr)
		}
	})

	t.Run("empty_icon_file", func(t *testing.T) {
		emptyIcon := filepath.Join(t.TempDir(), "empty_icon.png")
		if err := os.WriteFile(emptyIcon, []byte{}, 0644); err != nil {
			t.Fatalf("failed to create empty icon file: %v", err)
		}

		cfgData := fmt.Sprintf(`{
  "icon": %q,
  "tooltip": "Empty Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`, emptyIcon)

		cfgFile := createTempConfigFile(t, cfgData)
		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if !strings.Contains(stderrStr, "warning: tray icon file") || !strings.Contains(stderrStr, "is empty") {
			t.Errorf("expected empty icon warning in stderr, got: %s", stderrStr)
		}
	})

	t.Run("valid_icon_file", func(t *testing.T) {
		validIcon := filepath.Join(t.TempDir(), "valid_icon.png")
		if err := os.WriteFile(validIcon, []byte("fake-icon-bytes"), 0644); err != nil {
			t.Fatalf("failed to create valid icon file: %v", err)
		}

		cfgData := fmt.Sprintf(`{
  "icon": %q,
  "tooltip": "Valid Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`, validIcon)

		cfgFile := createTempConfigFile(t, cfgData)
		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if strings.Contains(stderrStr, "warning: failed to read tray icon") || strings.Contains(stderrStr, "is empty") {
			t.Errorf("did not expect icon warning in stderr, got: %s", stderrStr)
		}
	})

	t.Run("relative_icon_same_dir_as_config", func(t *testing.T) {
		subDir := filepath.Join(t.TempDir(), "subfolder")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("failed to create subfolder: %v", err)
		}

		iconFile := filepath.Join(subDir, "tray.png")
		if err := os.WriteFile(iconFile, []byte("subfolder-icon-bytes"), 0644); err != nil {
			t.Fatalf("failed to create icon file: %v", err)
		}

		cfgData := `{
  "icon": "tray.png",
  "tooltip": "Subdir Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`
		cfgFile := filepath.Join(subDir, "config.json")
		if err := os.WriteFile(cfgFile, []byte(cfgData), 0644); err != nil {
			t.Fatalf("failed to create config file: %v", err)
		}

		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if strings.Contains(stderrStr, "warning: failed to read tray icon") || strings.Contains(stderrStr, "is empty") {
			t.Errorf("expected relative icon in config dir to be found without warnings, got stderr: %s", stderrStr)
		}
	})

	t.Run("relative_icon_nested_dir_under_config", func(t *testing.T) {
		subDir := filepath.Join(t.TempDir(), "subfolder")
		assetsDir := filepath.Join(subDir, "assets")
		if err := os.MkdirAll(assetsDir, 0755); err != nil {
			t.Fatalf("failed to create assets dir: %v", err)
		}

		iconFile := filepath.Join(assetsDir, "tray.png")
		if err := os.WriteFile(iconFile, []byte("nested-icon-bytes"), 0644); err != nil {
			t.Fatalf("failed to create nested icon file: %v", err)
		}

		cfgData := `{
  "icon": "assets/tray.png",
  "tooltip": "Nested Subdir Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`
		cfgFile := filepath.Join(subDir, "config.json")
		if err := os.WriteFile(cfgFile, []byte(cfgData), 0644); err != nil {
			t.Fatalf("failed to create config file: %v", err)
		}

		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if strings.Contains(stderrStr, "warning: failed to read tray icon") || strings.Contains(stderrStr, "is empty") {
			t.Errorf("expected nested relative icon in config dir to be found without warnings, got stderr: %s", stderrStr)
		}
	})

	t.Run("relative_icon_empty_file_in_config_dir", func(t *testing.T) {
		subDir := filepath.Join(t.TempDir(), "subfolder")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("failed to create subfolder: %v", err)
		}

		emptyIcon := filepath.Join(subDir, "empty.png")
		if err := os.WriteFile(emptyIcon, []byte{}, 0644); err != nil {
			t.Fatalf("failed to create empty icon file: %v", err)
		}

		cfgData := `{
  "icon": "empty.png",
  "tooltip": "Empty Relative Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`
		cfgFile := filepath.Join(subDir, "config.json")
		if err := os.WriteFile(cfgFile, []byte(cfgData), 0644); err != nil {
			t.Fatalf("failed to create config file: %v", err)
		}

		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if !strings.Contains(stderrStr, "warning: tray icon file") || !strings.Contains(stderrStr, "is empty") {
			t.Errorf("expected empty icon warning in stderr, got: %s", stderrStr)
		}
		// 校验警告中包含经由配置文件目录寻址得到的最终解析绝对路径
		if !strings.Contains(stderrStr, emptyIcon) {
			t.Errorf("expected resolved path %q in warning, got: %s", emptyIcon, stderrStr)
		}
	})

	t.Run("relative_icon_nonexistent_both_config_dir_and_cwd", func(t *testing.T) {
		subDir := filepath.Join(t.TempDir(), "subfolder")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("failed to create subfolder: %v", err)
		}

		cfgData := `{
  "icon": "completely_missing_icon_12345.png",
  "tooltip": "Missing Relative Icon Test",
  "menu": [{"id": "item1", "text": "Item 1"}]
}`
		cfgFile := filepath.Join(subDir, "config.json")
		if err := os.WriteFile(cfgFile, []byte(cfgData), 0644); err != nil {
			t.Fatalf("failed to create config file: %v", err)
		}

		tp := startTestHost(t, "--config", cfgFile)

		line, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ready message: %v", err)
		}
		var ready ipc.ReadyMsg
		if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
			t.Fatalf("unexpected ready message: %s", line)
		}

		tp.writeLine(t, `{"type":"shutdown"}`)
		exitCode := tp.waitExit(t, 5*time.Second)
		if exitCode != 0 {
			t.Errorf("expected exit code 0, got %d", exitCode)
		}

		stderrStr := tp.stderr.String()
		if !strings.Contains(stderrStr, "warning: failed to read tray icon") {
			t.Errorf("expected failed to read icon warning in stderr, got: %s", stderrStr)
		}
	})
}

func TestIntegration_PendingNotifyDrainOnShutdown(t *testing.T) {
	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 等待 ready 握手
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v", err)
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}

	// 快速连续注入多个 notify 消息，随后紧接发送 shutdown 指令
	// 验证 ExitGuard 清理顺序中 dispatcher.Close() 先于 writer.Close() 执行，
	// 确保所有挂起的通知任务被先行排空并收到对应 ACK，避免消息丢失或向已关闭 writer 发送。
	const count = 5
	expectedIDs := make(map[string]bool)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("burst-notif-%d", i)
		expectedIDs[id] = true
		msg := ipc.NotifyMsg{
			Type:    ipc.TypeNotify,
			ID:      id,
			Title:   "Burst Title",
			Body:    "Burst Body",
			Urgency: "normal",
		}
		data, _ := json.Marshal(msg)
		tp.writeLine(t, string(data))
	}

	// 紧接着发送 shutdown
	tp.writeLine(t, `{"type":"shutdown"}`)

	// 验证在子进程退出前，所有挂起的通知都已由 dispatcher 排空并回发了 ACK
	receivedAcks := make(map[string]bool)
	for len(receivedAcks) < count {
		ackLine, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ack (received %d/%d): %v", len(receivedAcks), count, err)
		}
		var ack ipc.AckMsg
		if err := json.Unmarshal([]byte(ackLine), &ack); err != nil {
			t.Fatalf("failed to unmarshal ack line %q: %v", ackLine, err)
		}
		if ack.Type == ipc.TypeAck && ack.Ref == ipc.TypeNotify {
			receivedAcks[ack.ID] = true
		}
	}

	for id := range expectedIDs {
		if !receivedAcks[id] {
			t.Errorf("missing ack for notify ID %q", id)
		}
	}

	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

func TestIntegration_PendingNotifyDrainOnStdinEOF(t *testing.T) {
	cfgFile := createTempConfigFile(t, validConfigJSON)
	tp := startTestHost(t, "--config", cfgFile)

	// 等待 ready 握手
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v", err)
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}

	// 快速连续注入多个 notify 消息，随后立刻关闭 stdin (EOF)
	const count = 5
	expectedIDs := make(map[string]bool)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("eof-notif-%d", i)
		expectedIDs[id] = true
		msg := ipc.NotifyMsg{
			Type:    ipc.TypeNotify,
			ID:      id,
			Title:   "EOF Title",
			Body:    "EOF Body",
			Urgency: "normal",
		}
		data, _ := json.Marshal(msg)
		tp.writeLine(t, string(data))
	}

	// 立即关闭 stdin
	if err := tp.stdin.Close(); err != nil {
		t.Fatalf("failed to close stdin: %v", err)
	}

	// 验证在子进程自杀前，挂起通知均排空并回发 ACK
	receivedAcks := make(map[string]bool)
	for len(receivedAcks) < count {
		ackLine, err := tp.readLine(t, 5*time.Second)
		if err != nil {
			t.Fatalf("failed to read ack (received %d/%d): %v", len(receivedAcks), count, err)
		}
		var ack ipc.AckMsg
		if err := json.Unmarshal([]byte(ackLine), &ack); err != nil {
			t.Fatalf("failed to unmarshal ack line %q: %v", ackLine, err)
		}
		if ack.Type == ipc.TypeAck && ack.Ref == ipc.TypeNotify {
			receivedAcks[ack.ID] = true
		}
	}

	for id := range expectedIDs {
		if !receivedAcks[id] {
			t.Errorf("missing ack for notify ID %q", id)
		}
	}

	exitCode := tp.waitExit(t, 5*time.Second)
	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

