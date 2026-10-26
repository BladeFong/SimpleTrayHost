//go:build !linux && !darwin && !windows

package i18n

// detectSystemLocale 未适配平台的兜底实现：仅尝试 POSIX 环境变量。
// 探测失败静默返回空串，由上层回退默认 locale。
func detectSystemLocale() string {
	return detectFromEnv()
}
