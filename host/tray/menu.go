package tray

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/gogpu/systray"
	"simple-tray-host/config"
)

// ErrItemNotFound 当通过未知的 ID 查找或更新菜单项时返回。
var ErrItemNotFound = errors.New("item not found")

// ErrItemNotCheckable 当尝试更新不可勾选菜单项的勾选状态时返回。
var ErrItemNotCheckable = errors.New("item is not checkable")

// MenuEngine 负责基于配置构建原生系统托盘菜单树，并维护菜单项句柄索引以支持定向更新。
type MenuEngine struct {
	cfg             *config.Config
	onClick         func(actionID string, checked *bool)
	mu              sync.RWMutex
	items           map[string]*systray.MenuItem
	checkedStates   map[string]bool
	actions         map[string]func() // 菜单项 id → 点击响应闭包（原生点击与左键响应共用）
	leftClickAction func()            // 托盘图标左键单击响应闭包；nil 表示不响应
	iconLoader      func(path string) ([]byte, error)
}

// SetIconLoader 设置菜单项静态图标的读取函数（用于按配置文件目录解析路径并收集非致命错误）。
// 未设置时默认直接调用 os.ReadFile。
func (e *MenuEngine) SetIconLoader(loader func(path string) ([]byte, error)) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.iconLoader = loader
	e.mu.Unlock()
}

func (e *MenuEngine) applyItemIcon(nativeItem *systray.MenuItem, iconPath string) {
	if nativeItem == nil || iconPath == "" {
		return
	}
	loader := e.iconLoader
	var (
		data []byte
		err  error
	)
	if loader != nil {
		data, err = loader(iconPath)
	} else {
		data, err = os.ReadFile(iconPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to read menu item icon %q: %v\n", iconPath, err)
		} else if len(data) == 0 {
			fmt.Fprintf(os.Stderr, "warning: menu item icon file %q is empty\n", iconPath)
			return
		}
	}
	if err != nil || len(data) == 0 {
		return
	}
	nativeItem.SetIcon(data)
}

// NewMenuEngine 创建并初始化一个新的 MenuEngine 实例。
func NewMenuEngine(cfg *config.Config, onClick func(actionID string, checked *bool)) *MenuEngine {
	return &MenuEngine{
		cfg:           cfg,
		onClick:       onClick,
		items:         make(map[string]*systray.MenuItem),
		checkedStates: make(map[string]bool),
		actions:       make(map[string]func()),
	}
}

// Build 递归遍历配置中的菜单项列表构建原生托盘菜单树 *systray.Menu。
func (e *MenuEngine) Build() (*systray.Menu, error) {
	if e == nil || e.cfg == nil {
		return nil, config.ErrNilConfig
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.items = make(map[string]*systray.MenuItem)
	e.checkedStates = make(map[string]bool)
	e.actions = make(map[string]func())
	e.leftClickAction = nil

	root := systray.NewMenu()
	firstTopLevel, err := e.buildMenuTree(root, e.cfg.Menu, true)
	if err != nil {
		return nil, err
	}
	e.leftClickAction = e.resolveLeftClickAction(firstTopLevel)

	return root, nil
}

// resolveLeftClickAction 按配置解析左键单击响应闭包：
// 省略或 "first" 取首个可响应顶层项；"none" 禁用；其余视为菜单项 id。
func (e *MenuEngine) resolveLeftClickAction(firstTopLevel func()) func() {
	switch e.cfg.LeftClick {
	case "", config.LeftClickFirst:
		return firstTopLevel
	case config.LeftClickNone:
		return nil
	default:
		return e.actions[e.cfg.LeftClick]
	}
}

// TriggerLeftClick 执行托盘图标左键单击的配置响应（默认第一个可响应项）；
// 未配置目标、配置为 "none" 或目标当前被禁用时 no-op。
func (e *MenuEngine) TriggerLeftClick() {
	if e == nil {
		return
	}

	e.mu.RLock()
	action := e.leftClickAction
	e.mu.RUnlock()

	if action != nil {
		action()
	}
}

// buildMenuTree 递归构建菜单节点，并返回顶层首个可响应项的激活闭包。
func (e *MenuEngine) buildMenuTree(menu *systray.Menu, items []config.MenuItem, topLevel bool) (func(), error) {
	var firstTopLevel func()
	recordFirst := func(item *config.MenuItem, activate func()) {
		if topLevel && firstTopLevel == nil && !item.Disabled && activate != nil {
			firstTopLevel = activate
		}
	}

	for i := range items {
		item := &items[i]

		// 1. 分割线
		if item.Text == nil {
			menu.AddSeparator()
			continue
		}

		// 2. URL 跳转项（本地自闭环，不向父进程发送 IPC 事件）
		if item.URL != "" {
			url := item.URL
			var nativeItem *systray.MenuItem
			activate := func() {
				if nativeItem.IsDisabled() {
					return
				}
				if err := LaunchBrowser(url); err != nil {
					fmt.Fprintf(os.Stderr, "warning: failed to launch browser for %q: %v\n", url, err)
				}
			}
			nativeItem = menu.Add(*item.Text, activate)
			e.applyItemIcon(nativeItem, item.Icon)
			if item.Disabled {
				nativeItem.SetDisabled(true)
			}
			recordFirst(item, activate)
			continue
		}

		// 3. 子菜单容器（递归构建）
		if len(item.Submenu) > 0 {
			sub := systray.NewMenu()
			if _, err := e.buildMenuTree(sub, item.Submenu, false); err != nil {
				return nil, err
			}
			nativeItem := menu.AddSubmenu(*item.Text, sub)
			e.applyItemIcon(nativeItem, item.Icon)
			if item.Disabled {
				nativeItem.SetDisabled(true)
			}
			continue
		}

		// 4. 勾选项
		if item.Checked != nil {
			actionID := item.ID
			var nativeItem *systray.MenuItem
			activate := func() {
				if nativeItem.IsDisabled() {
					return
				}
				e.mu.Lock()
				curr := e.checkedStates[actionID]
				newChecked := !curr
				e.checkedStates[actionID] = newChecked
				nativeItem.SetChecked(newChecked)
				onClick := e.onClick
				e.mu.Unlock()

				if onClick != nil {
					onClick(actionID, &newChecked)
				}
			}
			nativeItem = menu.AddCheckbox(*item.Text, *item.Checked, activate)
			e.applyItemIcon(nativeItem, item.Icon)

			if item.Disabled {
				nativeItem.SetDisabled(true)
			}
			if actionID != "" {
				e.checkedStates[actionID] = *item.Checked
				e.items[actionID] = nativeItem
				e.actions[actionID] = activate
			}
			recordFirst(item, activate)
			continue
		}

		// 5. 普通动作项
		if item.ID != "" {
			actionID := item.ID
			var nativeItem *systray.MenuItem
			activate := func() {
				if nativeItem.IsDisabled() {
					return
				}
				e.mu.RLock()
				onClick := e.onClick
				e.mu.RUnlock()

				if onClick != nil {
					onClick(actionID, nil)
				}
			}
			nativeItem = menu.Add(*item.Text, activate)
			e.applyItemIcon(nativeItem, item.Icon)
			if item.Disabled {
				nativeItem.SetDisabled(true)
			}
			e.items[actionID] = nativeItem
			e.actions[actionID] = activate
			recordFirst(item, activate)
			continue
		}

		// 6. 无 ID 的展示项
		nativeItem := menu.Add(*item.Text, nil)
		e.applyItemIcon(nativeItem, item.Icon)
		if item.Disabled {
			nativeItem.SetDisabled(true)
		}
	}

	return firstTopLevel, nil
}

// UpdateItem 依据传入的 id 定向更新原生菜单项的属性（文本、勾选状态、禁用状态）。
func (e *MenuEngine) UpdateItem(id string, text *string, checked *bool, disabled *bool) error {
	if e == nil {
		return ErrItemNotFound
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	nativeItem, ok := e.items[id]
	if !ok {
		return ErrItemNotFound
	}

	if checked != nil {
		if _, isCheckable := e.checkedStates[id]; !isCheckable {
			return ErrItemNotCheckable
		}
	}

	if text != nil {
		nativeItem.SetLabel(*text)
	}
	if checked != nil {
		nativeItem.SetChecked(*checked)
		e.checkedStates[id] = *checked
	}
	if disabled != nil {
		nativeItem.SetDisabled(*disabled)
	}

	return nil
}

// GetItem 返回指定 id 关联的原生 *systray.MenuItem 句柄（仅在构建后有效）。
func (e *MenuEngine) GetItem(id string) (*systray.MenuItem, bool) {
	if e == nil {
		return nil, false
	}

	e.mu.RLock()
	defer e.mu.RUnlock()

	item, ok := e.items[id]
	return item, ok
}

// GetChecked 返回指定 id 菜单项的当前勾选状态。若未记录勾选状态则返回 (false, false)。
func (e *MenuEngine) GetChecked(id string) (bool, bool) {
	if e == nil {
		return false, false
	}

	e.mu.RLock()
	defer e.mu.RUnlock()

	checked, ok := e.checkedStates[id]
	return checked, ok
}
