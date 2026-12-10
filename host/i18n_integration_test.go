package main

// i18n 启动期解析与运行期语言热切换（协议 v2 setLocale）的端到端集成测试（linux 可跑）：
// 启动期：验证 main.go 的 ResolveConfig 单点接线在真实二进制下的行为——
// i18n 块启用时不破坏启动、资源目录按配置文件所在目录寻址、
// 资源缺失/全损坏软降级不阻塞消息处理。
// 运行期：验证 setLocale 五步协议语义——非法标签→INVALID_JSON、同 locale→no-op+ack、
// 未启用 i18n→no-op+ack、资源不可用→RESOURCE_NOT_FOUND 且原菜单 update 仍命中、
// 成功→ack 且新菜单 update 命中。
// 说明：菜单译文不经过 stdio IPC 暴露，译文正确性由 i18n 包单测覆盖；
// 本文件只断言可通过 stdout/stderr/stdin 观察的契约。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"simple-tray-host/ipc"
)

// writeI18nResourceDir 在配置文件所在目录下创建 i18n 资源目录并落盘资源文件。
func writeI18nResourceDir(t *testing.T, configPath, dirName string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(configPath), dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("failed to create i18n resource dir: %v", err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("failed to write i18n resource %s: %v", name, err)
		}
	}
	return dir
}

func waitForReady(t *testing.T, tp *testProcess) ipc.ReadyMsg {
	t.Helper()
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read ready message: %v, stderr: %s", err, tp.stderr.String())
	}
	var ready ipc.ReadyMsg
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != ipc.TypeReady {
		t.Fatalf("unexpected ready message: %s", line)
	}
	return ready
}

// TestIntegration_I18n_LocaleFlagStartup 启用 i18n 块 + --locale 启动参数：
// 宿主必须正常 ready、资源目录按配置文件所在目录寻址命中（无任何 i18n 告警）、
// shutdown 干净退出。--locale 覆盖 config locale 的取值语义由单测覆盖
//（译文不经 IPC 暴露），此处验证接线后启动路径整体不受损。
func TestIntegration_I18n_LocaleFlagStartup(t *testing.T) {
	cfgFile := createTempConfigFile(t, `{
  "icon": "icons/icon.png",
  "tooltip": "Settings & Options",
  "i18n": {"locale": "zh-CN"},
  "menu": [
    {"id": "open-console", "text": "Open Console"},
    {"id": "quit-app", "text": "Quit"}
  ]
}`)
	writeI18nResourceDir(t, cfgFile, "i18n", map[string]string{
		"zh-CN.json": `{"Open Console": "打开控制台", "Quit": "退出"}`,
		"zh-TW.json": `{"Open Console": "開啟控制台", "Quit": "結束"}`,
	})

	tp := startTestHost(t, "--config", cfgFile, "--locale", "zh-TW")
	waitForReady(t, tp)

	if stderrStr := tp.stderr.String(); strings.Contains(stderrStr, "i18n") {
		t.Errorf("i18n-enabled startup with resolvable resource dir must not warn, got stderr: %s", stderrStr)
	}

	tp.writeLine(t, `{"type":"shutdown"}`)
	if exitCode := tp.waitExit(t, 5*time.Second); exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

// TestIntegration_I18n_MissingDirSoftDegradation 资源目录不存在：
// 不得阻塞启动（ready 正常到达），仅输出 stderr 告警，且后续消息照常处理。
func TestIntegration_I18n_MissingDirSoftDegradation(t *testing.T) {
	cfgFile := createTempConfigFile(t, `{
  "icon": "icons/icon.png",
  "tooltip": "Settings & Options",
  "i18n": {"dir": "i18n-missing"},
  "menu": [
    {"id": "open-console", "text": "Open Console"},
    {"id": "quit-app", "text": "Quit"}
  ]
}`)

	tp := startTestHost(t, "--config", cfgFile)
	waitForReady(t, tp)

	stderrStr := tp.stderr.String()
	if !strings.Contains(stderrStr, "failed to read i18n resource dir") {
		t.Errorf("expected missing-dir warning in stderr, got: %s", stderrStr)
	}

	// 软降级后宿主必须继续正常处理消息
	notifyBytes, _ := json.Marshal(ipc.NotifyMsg{
		Type:    ipc.TypeNotify,
		ID:      "i18n-degraded-notif",
		Title:   "After I18n Degradation",
		Body:    "host must keep serving after i18n soft degradation",
		Urgency: "normal",
	})
	tp.writeLine(t, string(notifyBytes))

	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read notify ack after i18n degradation: %v", err)
	}
	var ack ipc.AckMsg
	if err := json.Unmarshal([]byte(line), &ack); err != nil {
		t.Fatalf("failed to parse ack %q: %v", line, err)
	}
	if ack.Type != ipc.TypeAck || ack.Ref != ipc.TypeNotify || ack.ID != "i18n-degraded-notif" {
		t.Errorf("unexpected ack after i18n degradation: %+v", ack)
	}

	tp.writeLine(t, `{"type":"shutdown"}`)
	if exitCode := tp.waitExit(t, 5*time.Second); exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

// TestIntegration_I18n_AllCorruptDir 资源目录存在但全部文件损坏：
// ready 正常到达，stderr 必须输出区分于「目录不可读」的全损坏告警（F 返工文案）。
func TestIntegration_I18n_AllCorruptDir(t *testing.T) {
	cfgFile := createTempConfigFile(t, `{
  "icon": "icons/icon.png",
  "tooltip": "Settings & Options",
  "i18n": {},
  "menu": [
    {"id": "open-console", "text": "Open Console"},
    {"id": "quit-app", "text": "Quit"}
  ]
}`)
	writeI18nResourceDir(t, cfgFile, "i18n", map[string]string{
		"broken.json": `{"k": truncated`,
	})

	tp := startTestHost(t, "--config", cfgFile)
	waitForReady(t, tp)

	stderrStr := tp.stderr.String()
	if !strings.Contains(stderrStr, "all i18n resource files in") || !strings.Contains(stderrStr, "unusable") {
		t.Errorf("expected all-files-unusable warning in stderr, got: %s", stderrStr)
	}

	tp.writeLine(t, `{"type":"shutdown"}`)
	if exitCode := tp.waitExit(t, 5*time.Second); exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

// ---- 运行期 setLocale（协议 v2）五步语义集成测试 ----

// setLocaleTestConfig 构建启用 i18n 的测试配置：en-US 为启动选中 locale，
// 资源目录含 en-US / zh-TW 两张表；fr-FR 无任何资源（资源不可用路径用）。
func setLocaleTestConfig(t *testing.T) string {
	t.Helper()
	cfgFile := createTempConfigFile(t, `{
  "icon": "icons/icon.png",
  "tooltip": "Settings & Options",
  "i18n": {"locale": "en-US"},
  "menu": [
    {"id": "open-console", "text": "Open Console"},
    {"id": "quit-app", "text": "Quit"}
  ]
}`)
	writeI18nResourceDir(t, cfgFile, "i18n", map[string]string{
		"en-US.json": `{"Open Console": "Open Console (EN)", "Quit": "Quit (EN)"}`,
		"zh-TW.json": `{"Open Console": "開啟控制台", "Quit": "結束"}`,
	})
	return cfgFile
}

// readTypedLine 读取一行 stdout 并解码 type 字段，供消息序列断言区分 error/ack。
func readTypedLine(t *testing.T, tp *testProcess) (msgType, line string) {
	t.Helper()
	line, err := tp.readLine(t, 5*time.Second)
	if err != nil {
		t.Fatalf("failed to read stdout line: %v, stderr: %s", err, tp.stderr.String())
	}
	var env struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		t.Fatalf("failed to parse message %q: %v", line, err)
	}
	return env.Type, line
}

func decodeAck(t *testing.T, line string) ipc.AckMsg {
	t.Helper()
	var ack ipc.AckMsg
	if err := json.Unmarshal([]byte(line), &ack); err != nil {
		t.Fatalf("failed to parse ack %q: %v", line, err)
	}
	return ack
}

func decodeError(t *testing.T, line string) ipc.ErrorMsg {
	t.Helper()
	var errMsg ipc.ErrorMsg
	if err := json.Unmarshal([]byte(line), &errMsg); err != nil {
		t.Fatalf("failed to parse error %q: %v", line, err)
	}
	return errMsg
}

func sendSetLocale(t *testing.T, tp *testProcess, id, locale string) {
	t.Helper()
	data, _ := json.Marshal(ipc.SetLocaleMsg{
		Type:   ipc.TypeSetLocale,
		ID:     id,
		Locale: locale,
	})
	tp.writeLine(t, string(data))
}

func sendUpdateText(t *testing.T, tp *testProcess, id, text string) {
	t.Helper()
	data, _ := json.Marshal(ipc.UpdateMsg{
		Type: ipc.TypeUpdate,
		ID:   id,
		Text: &text,
	})
	tp.writeLine(t, string(data))
}

func expectShutdownCleanExit(t *testing.T, tp *testProcess) {
	t.Helper()
	tp.writeLine(t, `{"type":"shutdown"}`)
	if exitCode := tp.waitExit(t, 5*time.Second); exitCode != 0 {
		t.Errorf("expected exit code 0, got %d, stderr: %s", exitCode, tp.stderr.String())
	}
}

// TestIntegration_SetLocale_InvalidTag 协议规则 1：归一化后为空的非法标签
//（如 POSIX 保留名 "C"）→ 非致命 INVALID_JSON，无 ack，原菜单 update 继续命中。
func TestIntegration_SetLocale_InvalidTag(t *testing.T) {
	tp := startTestHost(t, "--config", setLocaleTestConfig(t))
	waitForReady(t, tp)

	sendSetLocale(t, tp, "sl-invalid", "C")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeError {
		t.Fatalf("expected error for invalid locale tag, got type %q (%s)", msgType, line)
	} else {
		errMsg := decodeError(t, line)
		if errMsg.Code != ipc.ErrCodeInvalidJSON || errMsg.Fatal {
			t.Errorf("expected non-fatal INVALID_JSON, got %+v", errMsg)
		}
		if !strings.Contains(errMsg.Message, "not a valid BCP47 tag") {
			t.Errorf("expected BCP47 validation message, got: %s", errMsg.Message)
		}
	}

	// 失败切换后原菜单 update 必须继续命中（ID 结构不变）
	sendUpdateText(t, tp, "open-console", "Console (updated)")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("expected update ack after failed setLocale, got type %q (%s)", msgType, line)
	} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeUpdate || ack.ID != "open-console" {
		t.Errorf("unexpected update ack: %+v", ack)
	}

	expectShutdownCleanExit(t, tp)
}

// TestIntegration_SetLocale_SameLocaleNoop 协议规则 2：与当前生效 locale 相同
// → 幂等 no-op + ack（ref=setLocale），不得报错。归一化等价形式
//（en_US.UTF-8 → en-US）同样走 no-op，不重建菜单。
func TestIntegration_SetLocale_SameLocaleNoop(t *testing.T) {
	tp := startTestHost(t, "--config", setLocaleTestConfig(t))
	waitForReady(t, tp)

	for _, locale := range []string{"en-US", "en_US.UTF-8"} {
		sendSetLocale(t, tp, "sl-noop", locale)
		if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
			t.Fatalf("setLocale %q to current locale must ack, got type %q (%s)", locale, msgType, line)
		} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeSetLocale || ack.ID != "sl-noop" {
			t.Errorf("unexpected setLocale ack for %q: %+v", locale, ack)
		}
	}

	expectShutdownCleanExit(t, tp)
}

// TestIntegration_SetLocale_NoI18nBlock 协议规则 3：未启用 i18n 块
// → no-op + ack（无任何语言相关文案可切换），不得报错。
func TestIntegration_SetLocale_NoI18nBlock(t *testing.T) {
	cfgFile := createTempConfigFile(t, `{
  "icon": "icons/icon.png",
  "tooltip": "Plain Host",
  "menu": [
    {"id": "open-console", "text": "Open Console"},
    {"id": "quit-app", "text": "Quit"}
  ]
}`)
	tp := startTestHost(t, "--config", cfgFile)
	waitForReady(t, tp)

	sendSetLocale(t, tp, "sl-plain", "zh-CN")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("setLocale on i18n-less config must no-op ack, got type %q (%s)", msgType, line)
	} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeSetLocale || ack.ID != "sl-plain" {
		t.Errorf("unexpected setLocale ack: %+v", ack)
	}

	// no-op 之后宿主继续正常处理消息
	sendUpdateText(t, tp, "quit-app", "Exit (updated)")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("expected update ack after no-op setLocale, got type %q (%s)", msgType, line)
	}

	expectShutdownCleanExit(t, tp)
}

// TestIntegration_SetLocale_UnavailableKeepsMenu 协议规则 4：目标 locale 无任何
// 可用资源表 → 非致命 RESOURCE_NOT_FOUND，无 ack，原菜单 update 继续命中。
func TestIntegration_SetLocale_UnavailableKeepsMenu(t *testing.T) {
	tp := startTestHost(t, "--config", setLocaleTestConfig(t))
	waitForReady(t, tp)

	sendSetLocale(t, tp, "sl-unavailable", "fr-FR")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeError {
		t.Fatalf("expected error for unavailable locale, got type %q (%s)", msgType, line)
	} else {
		errMsg := decodeError(t, line)
		if errMsg.Code != ipc.ErrCodeResourceNotFound || errMsg.Fatal {
			t.Errorf("expected non-fatal RESOURCE_NOT_FOUND, got %+v", errMsg)
		}
		if !strings.Contains(errMsg.Message, "fr-FR") {
			t.Errorf("expected error to mention requested locale, got: %s", errMsg.Message)
		}
	}

	// 失败切换后原菜单 update 必须继续命中
	sendUpdateText(t, tp, "open-console", "Console (still here)")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("expected update ack on kept menu, got type %q (%s)", msgType, line)
	} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeUpdate || ack.ID != "open-console" {
		t.Errorf("unexpected update ack: %+v", ack)
	}

	expectShutdownCleanExit(t, tp)
}

// TestIntegration_SetLocale_SuccessRebuild 协议规则 5：合法且可用的切换请求
// → ack（ref=setLocale），新引擎按原 ID 结构重建，update 继续命中；
// 成功后再发同 locale 请求走 no-op ack，往返切回亦成功。
func TestIntegration_SetLocale_SuccessRebuild(t *testing.T) {
	tp := startTestHost(t, "--config", setLocaleTestConfig(t))
	waitForReady(t, tp)

	// 成功切换到 zh-TW
	sendSetLocale(t, tp, "sl-success", "zh-TW")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("successful setLocale must ack, got type %q (%s)", msgType, line)
	} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeSetLocale || ack.ID != "sl-success" {
		t.Errorf("unexpected setLocale ack: %+v", ack)
	}

	// 新引擎 update 命中（ID 结构与原始 config 一致）
	sendUpdateText(t, tp, "open-console", "開啟控制台（更新）")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("expected update ack on rebuilt menu, got type %q (%s)", msgType, line)
	} else if ack := decodeAck(t, line); ack.Ref != ipc.TypeUpdate || ack.ID != "open-console" {
		t.Errorf("unexpected update ack after rebuild: %+v", ack)
	}

	// 当前已是 zh-TW：再次请求同 locale → no-op ack
	sendSetLocale(t, tp, "sl-noop-after", "zh-TW")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("repeated setLocale to current locale must no-op ack, got type %q (%s)", msgType, line)
	}

	// 往返切回 en-US：再次成功重建
	sendSetLocale(t, tp, "sl-back", "en-US")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("switch back to en-US must ack, got type %q (%s)", msgType, line)
	}

	// 切回后 update 仍命中
	sendUpdateText(t, tp, "quit-app", "Quit (final)")
	if msgType, line := readTypedLine(t, tp); msgType != ipc.TypeAck {
		t.Fatalf("expected update ack after switch back, got type %q (%s)", msgType, line)
	}

	expectShutdownCleanExit(t, tp)
}
