//go:build linux

package i18n

// detectSystemLocale 返回 Linux 平台的系统语言标签。
// 纯环境变量方案（LC_ALL/LC_MESSAGES/LANG），零 CGO、零外部进程。
func detectSystemLocale() string {
	return detectFromEnv()
}
