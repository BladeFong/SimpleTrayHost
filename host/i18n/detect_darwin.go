//go:build darwin

package i18n

import (
	"os/exec"
	"strings"
)

// detectSystemLocale 返回 macOS 平台的系统语言标签。
// 通过 exec `defaults read -g AppleLocale` 读取全局区域设置（GUI 场景的主来源，
// 输出形如 zh-Hans-CN 或 zh_CN@rg=cnzzzz），探测失败回退 POSIX 环境变量
// （覆盖终端直接拉起场景）。exec 子进程方案纯 Go 实现，零 CGO。
func detectSystemLocale() string {
	if out, err := exec.Command("defaults", "read", "-g", "AppleLocale").Output(); err == nil {
		if tag := NormalizeTag(strings.TrimSpace(string(out))); tag != "" {
			return tag
		}
	}
	return detectFromEnv()
}
