//go:build !windows

package i18n

import "os"

// detectFromEnv 从 POSIX 风格环境变量探测系统语言。
// 优先级：LC_ALL > LC_MESSAGES > LANG（与 gettext 语义一致）。
// 值形如 zh_CN.UTF-8，经 NormalizeTag 归一化为 zh-CN；
// C/POSIX 等保留 locale 视为探测失败返回空串。
func detectFromEnv() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if tag := NormalizeTag(os.Getenv(key)); tag != "" {
			return tag
		}
	}
	return ""
}
