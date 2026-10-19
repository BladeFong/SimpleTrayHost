package tray

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"sync"
)

var (
	// ErrEmptyURL 当传入的 URL 为空或全为空白字符时返回。
	ErrEmptyURL = errors.New("url is empty")
	// ErrInvalidScheme 当 URL 协议不是 http 或 https 时返回。
	ErrInvalidScheme = errors.New("invalid url scheme: only http and https are supported")
	// ErrMissingHost 当 URL 缺失主机名时返回。
	ErrMissingHost = errors.New("url host is empty")
	// ErrShellExecute 表示 Windows 平台下 ShellExecuteW 调用失败。
	ErrShellExecute = errors.New("ShellExecuteW failed")
)

var (
	runnerMu                sync.RWMutex
	commandRunner           = defaultCommandRunner
	commandRunnerOverridden bool
)

// defaultCommandRunner 默认的命令执行器，异步非阻塞启动命令，并在子进程退出后异步回收资源。
func defaultCommandRunner(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

// runCommand 在读锁保护下获取当前的命令执行器并执行。
func runCommand(name string, args ...string) error {
	runnerMu.RLock()
	runner := commandRunner
	runnerMu.RUnlock()
	return runner(name, args...)
}

// SetCommandRunner 替换当前的命令执行器，并返回一个恢复原执行器的函数，主要用于单元测试。
func SetCommandRunner(runner func(name string, args ...string) error) func() {
	runnerMu.Lock()
	prev := commandRunner
	prevOverridden := commandRunnerOverridden
	commandRunner = runner
	commandRunnerOverridden = true
	runnerMu.Unlock()
	return func() {
		runnerMu.Lock()
		commandRunner = prev
		commandRunnerOverridden = prevOverridden
		runnerMu.Unlock()
	}
}

// ResetCommandRunner 将命令执行器重置为默认实现。
func ResetCommandRunner() {
	runnerMu.Lock()
	commandRunner = defaultCommandRunner
	commandRunnerOverridden = false
	runnerMu.Unlock()
}

func isCommandRunnerOverridden() bool {
	runnerMu.RLock()
	defer runnerMu.RUnlock()
	return commandRunnerOverridden
}

// LaunchBrowser 校验 rawURL 并异步调起系统默认浏览器打开该网页。
// 仅允许 http:// 与 https:// 协议，杜绝非法协议或命令注入风险；
// 采用异步非阻塞方式执行，绝不阻塞主事件循环。
func LaunchBrowser(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ErrEmptyURL
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: %q", ErrInvalidScheme, u.Scheme)
	}

	if u.Host == "" {
		return ErrMissingHost
	}

	return openBrowser(trimmed)
}
