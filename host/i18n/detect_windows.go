//go:build windows

package i18n

import (
	"golang.org/x/sys/windows"
)

// detectSystemLocale 返回 Windows 平台当前用户的 UI 语言标签。
// 使用 x/sys/windows 纯 Go syscall 封装（kernel32.GetUserPreferredUILanguages，
// MUI_LANGUAGE_NAME 格式返回如 "zh-CN" 的标签列表，按用户偏好排序），零 CGO。
// 注意：x/sys v0.47.0 未导出 GetUserDefaultLocaleName，本包采用语义等价且
// 返回优先级列表的 GetUserPreferredUILanguages(MUI_LANGUAGE_NAME) 替代。
// 探测失败静默返回空串，由上层回退默认 locale。
func detectSystemLocale() string {
	languages, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(languages) == 0 {
		return ""
	}
	return NormalizeTag(languages[0])
}
