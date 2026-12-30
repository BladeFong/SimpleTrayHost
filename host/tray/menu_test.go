package tray

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/gogpu/systray"
	"simple-tray-host/config"
)

// triggerClick invokes the internal OnClick callback of a *systray.MenuItem.
func triggerClick(t *testing.T, item *systray.MenuItem) {
	t.Helper()
	if item == nil {
		t.Fatal("cannot trigger click on nil item")
	}

	itemElem := reflect.ValueOf(item).Elem()
	implField := itemElem.FieldByName("impl")
	if !implField.IsValid() {
		t.Fatal("item.impl field not found")
	}

	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	if implPtr.IsNil() {
		t.Fatal("item.impl is nil")
	}

	internalElem := implPtr.Elem()
	onClickField := internalElem.FieldByName("OnClick")
	if !onClickField.IsValid() {
		t.Fatal("OnClick field not found")
	}

	fnVal := reflect.NewAt(onClickField.Type(), unsafe.Pointer(onClickField.UnsafeAddr())).Elem()
	fn, ok := fnVal.Interface().(func())
	if !ok {
		t.Fatalf("OnClick is not func(), got %T", fnVal.Interface())
	}
	if fn == nil {
		t.Fatal("OnClick callback is nil")
	}
	fn()
}

// getLabel extracts the internal Label string from a *systray.MenuItem.
func getLabel(t *testing.T, item *systray.MenuItem) string {
	t.Helper()
	itemElem := reflect.ValueOf(item).Elem()
	implField := itemElem.FieldByName("impl")
	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	internalElem := implPtr.Elem()
	labelField := internalElem.FieldByName("Label")
	labelVal := reflect.NewAt(labelField.Type(), unsafe.Pointer(labelField.UnsafeAddr())).Elem()
	return labelVal.Interface().(string)
}

// getItemType extracts the internal MenuItemType from a *systray.MenuItem.
func getItemType(t *testing.T, item *systray.MenuItem) systray.MenuItemType {
	t.Helper()
	itemElem := reflect.ValueOf(item).Elem()
	implField := itemElem.FieldByName("impl")
	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	internalElem := implPtr.Elem()
	typeField := internalElem.FieldByName("Type")
	typeVal := reflect.NewAt(typeField.Type(), unsafe.Pointer(typeField.UnsafeAddr())).Elem()
	return typeVal.Interface().(systray.MenuItemType)
}

// getMenuCount returns the number of items in a *systray.Menu.
func getMenuCount(t *testing.T, menu *systray.Menu) int {
	t.Helper()
	menuElem := reflect.ValueOf(menu).Elem()
	implField := menuElem.FieldByName("impl")
	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	itemsField := implPtr.Elem().FieldByName("Items")
	return itemsField.Len()
}

// getMenuItemAt returns a *systray.MenuItem wrapping the item at index in a *systray.Menu.
func getMenuItemAt(t *testing.T, menu *systray.Menu, index int) *systray.MenuItem {
	t.Helper()
	menuElem := reflect.ValueOf(menu).Elem()
	implField := menuElem.FieldByName("impl")
	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	itemsField := implPtr.Elem().FieldByName("Items")
	if index < 0 || index >= itemsField.Len() {
		t.Fatalf("index %d out of bounds for menu length %d", index, itemsField.Len())
	}
	itemInternalPtr := itemsField.Index(index)

	retItem := &systray.MenuItem{}
	retElem := reflect.ValueOf(retItem).Elem()
	retImplField := retElem.FieldByName("impl")
	reflect.NewAt(retImplField.Type(), unsafe.Pointer(retImplField.UnsafeAddr())).Elem().Set(itemInternalPtr)
	return retItem
}

// TestNewMenuEngine verifies initialization of MenuEngine.
func TestNewMenuEngine(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
	}
	engine := NewMenuEngine(cfg, nil)
	if engine == nil {
		t.Fatal("expected non-nil MenuEngine")
	}
	if engine.cfg != cfg {
		t.Errorf("cfg = %v, want %v", engine.cfg, cfg)
	}
	if engine.items == nil {
		t.Error("expected items map to be initialized")
	}
	if engine.checkedStates == nil {
		t.Error("expected checkedStates map to be initialized")
	}
	if _, ok := engine.GetItem("any"); ok {
		t.Error("expected GetItem to return false before build")
	}
	if _, ok := engine.GetChecked("any"); ok {
		t.Error("expected GetChecked to return false before build")
	}
}

// TestMenuEngine_Build_NilConfig verifies error return when engine or config is nil.
func TestMenuEngine_Build_NilConfig(t *testing.T) {
	var nilEngine *MenuEngine
	menu, err := nilEngine.Build()
	if !errors.Is(err, config.ErrNilConfig) {
		t.Errorf("expected ErrNilConfig, got %v", err)
	}
	if menu != nil {
		t.Error("expected nil menu on nil engine")
	}

	engineWithNilCfg := NewMenuEngine(nil, nil)
	menu, err = engineWithNilCfg.Build()
	if !errors.Is(err, config.ErrNilConfig) {
		t.Errorf("expected ErrNilConfig, got %v", err)
	}
	if menu != nil {
		t.Error("expected nil menu on nil config")
	}
}

// TestMenuEngine_Build_EmptyMenu verifies building an empty menu tree.
func TestMenuEngine_Build_EmptyMenu(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu:    []config.MenuItem{},
	}
	engine := NewMenuEngine(cfg, nil)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if menu == nil {
		t.Fatal("expected non-nil menu")
	}
	if count := getMenuCount(t, menu); count != 0 {
		t.Errorf("expected 0 items, got %d", count)
	}
}

// TestMenuEngine_Build_Separator verifies separator creation and properties.
func TestMenuEngine_Build_Separator(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{Text: nil},
		},
	}
	engine := NewMenuEngine(cfg, nil)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 1 {
		t.Fatalf("expected 1 item, got %d", count)
	}
	sepItem := getMenuItemAt(t, menu, 0)
	if itemType := getItemType(t, sepItem); itemType != systray.MenuItemSeparator {
		t.Errorf("expected MenuItemSeparator, got %v", itemType)
	}
}

// TestMenuEngine_Build_URLItem verifies URL item handling and browser launch.
func TestMenuEngine_Build_URLItem(t *testing.T) {
	var launchedURL string
	var runnerMu sync.Mutex
	restore := SetCommandRunner(func(name string, args ...string) error {
		runnerMu.Lock()
		defer runnerMu.Unlock()
		if len(args) > 0 {
			launchedURL = args[len(args)-1]
		}
		return nil
	})
	defer restore()

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				Text: config.StringPtr("Open Docs"),
				URL:  "https://example.com/docs",
			},
			{
				Text:     config.StringPtr("Disabled Link"),
				URL:      "https://example.com/disabled",
				Disabled: true,
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 2 {
		t.Fatalf("expected 2 items, got %d", count)
	}

	// 1. Normal URL item
	urlItem := getMenuItemAt(t, menu, 0)
	if getLabel(t, urlItem) != "Open Docs" {
		t.Errorf("label = %q, want 'Open Docs'", getLabel(t, urlItem))
	}
	if getItemType(t, urlItem) != systray.MenuItemNormal {
		t.Errorf("expected MenuItemNormal, got %v", getItemType(t, urlItem))
	}
	if urlItem.IsDisabled() {
		t.Error("expected urlItem to be enabled")
	}

	triggerClick(t, urlItem)
	runnerMu.Lock()
	gotURL := launchedURL
	runnerMu.Unlock()
	if gotURL != "https://example.com/docs" {
		t.Errorf("launched URL = %q, want 'https://example.com/docs'", gotURL)
	}

	// 2. Disabled URL item
	disabledItem := getMenuItemAt(t, menu, 1)
	if !disabledItem.IsDisabled() {
		t.Error("expected disabledItem to be disabled")
	}
	runnerMu.Lock()
	launchedURL = ""
	runnerMu.Unlock()

	triggerClick(t, disabledItem)
	runnerMu.Lock()
	gotURL = launchedURL
	runnerMu.Unlock()
	if gotURL != "" {
		t.Errorf("expected no URL launch on disabled item, got %q", gotURL)
	}
}

// TestMenuEngine_Build_URLItem_LaunchFailureWarning verifies that when LaunchBrowser fails,
// a warning message is formatted and written to os.Stderr.
func TestMenuEngine_Build_URLItem_LaunchFailureWarning(t *testing.T) {
	restore := SetCommandRunner(func(name string, args ...string) error {
		return errors.New("simulated browser launch failure")
	})
	defer restore()

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				Text: config.StringPtr("Failing Link"),
				URL:  "https://example.com/fail",
			},
			{
				Text:     config.StringPtr("Disabled Link"),
				URL:      "https://example.com/disabled-fail",
				Disabled: true,
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 1. Capture os.Stderr during click on failing link
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	os.Stderr = w

	urlItem := getMenuItemAt(t, menu, 0)
	triggerClick(t, urlItem)

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()

	output := buf.String()
	expectedSub := `warning: failed to launch browser for "https://example.com/fail":`
	if !strings.Contains(output, expectedSub) {
		t.Errorf("expected stderr to contain %q, got %q", expectedSub, output)
	}
	if !strings.Contains(output, "simulated browser launch failure") {
		t.Errorf("expected stderr to contain error reason, got %q", output)
	}

	// 2. Disabled link should not write to os.Stderr
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	os.Stderr = w2

	disabledItem := getMenuItemAt(t, menu, 1)
	triggerClick(t, disabledItem)

	_ = w2.Close()
	os.Stderr = origStderr

	var buf2 bytes.Buffer
	_, _ = io.Copy(&buf2, r2)
	_ = r2.Close()

	if buf2.Len() != 0 {
		t.Errorf("expected no stderr output for disabled item, got %q", buf2.String())
	}
}

// TestMenuEngine_Build_ActionItem verifies normal action item click reporting and disabled state.
func TestMenuEngine_Build_ActionItem(t *testing.T) {
	var (
		actionCalled bool
		calledID     string
		calledCheck  *bool
		callCount    int
	)

	onClick := func(actionID string, checked *bool) {
		actionCalled = true
		calledID = actionID
		calledCheck = checked
		callCount++
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "act_normal",
				Text: config.StringPtr("Normal Action"),
			},
			{
				ID:       "act_disabled",
				Text:     config.StringPtr("Disabled Action"),
				Disabled: true,
			},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 2 {
		t.Fatalf("expected 2 items, got %d", count)
	}

	// 1. Verify act_normal
	item, ok := engine.GetItem("act_normal")
	if !ok || item == nil {
		t.Fatal("expected act_normal to be in engine.items")
	}
	if getLabel(t, item) != "Normal Action" {
		t.Errorf("label = %q, want 'Normal Action'", getLabel(t, item))
	}
	if item.IsDisabled() {
		t.Error("expected act_normal to be enabled")
	}
	if _, ok := engine.GetChecked("act_normal"); ok {
		t.Error("expected GetChecked to return false for non-checkbox item")
	}

	triggerClick(t, item)
	if !actionCalled {
		t.Fatal("expected onClick to be called")
	}
	if calledID != "act_normal" {
		t.Errorf("calledID = %q, want 'act_normal'", calledID)
	}
	if calledCheck != nil {
		t.Errorf("expected calledCheck == nil for normal action, got %v", *calledCheck)
	}
	if callCount != 1 {
		t.Errorf("callCount = %d, want 1", callCount)
	}

	// Click again to verify multiple invocations
	triggerClick(t, item)
	if callCount != 2 {
		t.Errorf("callCount = %d, want 2", callCount)
	}

	// 2. Verify act_disabled
	disItem, ok := engine.GetItem("act_disabled")
	if !ok || disItem == nil {
		t.Fatal("expected act_disabled to be in engine.items")
	}
	if !disItem.IsDisabled() {
		t.Error("expected act_disabled to be disabled")
	}

	actionCalled = false
	triggerClick(t, disItem)
	if actionCalled {
		t.Error("expected onClick NOT to be called on disabled item")
	}
}

// TestMenuEngine_Build_CheckboxItem verifies checkbox item toggle, UI update, and click reporting.
func TestMenuEngine_Build_CheckboxItem(t *testing.T) {
	var (
		lastID      string
		lastChecked *bool
		callCount   int
	)

	onClick := func(actionID string, checked *bool) {
		lastID = actionID
		lastChecked = checked
		callCount++
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:      "chk_initial_false",
				Text:    config.StringPtr("Auto Start"),
				Checked: config.BoolPtr(false),
			},
			{
				ID:      "chk_initial_true",
				Text:    config.StringPtr("Notifications"),
				Checked: config.BoolPtr(true),
			},
			{
				ID:       "chk_disabled",
				Text:     config.StringPtr("Disabled Checkbox"),
				Checked:  config.BoolPtr(false),
				Disabled: true,
			},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 3 {
		t.Fatalf("expected 3 items, got %d", count)
	}

	// 1. Initial false -> click -> true -> click -> false
	item1, ok := engine.GetItem("chk_initial_false")
	if !ok || item1 == nil {
		t.Fatal("item1 not found")
	}
	if getItemType(t, item1) != systray.MenuItemCheckbox {
		t.Errorf("expected MenuItemCheckbox, got %v", getItemType(t, item1))
	}
	if item1.IsChecked() {
		t.Error("expected item1 initially unchecked")
	}
	chkVal, hasChk := engine.GetChecked("chk_initial_false")
	if !hasChk || chkVal {
		t.Errorf("GetChecked = (%v, %v), want (false, true)", chkVal, hasChk)
	}

	// First click: false -> true
	triggerClick(t, item1)
	if callCount != 1 || lastID != "chk_initial_false" {
		t.Fatalf("callCount = %d, lastID = %q", callCount, lastID)
	}
	if lastChecked == nil || *lastChecked != true {
		t.Fatalf("expected lastChecked == true, got %v", lastChecked)
	}
	if !item1.IsChecked() {
		t.Error("expected native item1 to be checked after click")
	}
	chkVal, hasChk = engine.GetChecked("chk_initial_false")
	if !hasChk || !chkVal {
		t.Errorf("GetChecked = (%v, %v), want (true, true)", chkVal, hasChk)
	}

	// Second click: true -> false
	triggerClick(t, item1)
	if callCount != 2 {
		t.Fatalf("callCount = %d, want 2", callCount)
	}
	if lastChecked == nil || *lastChecked != false {
		t.Fatalf("expected lastChecked == false, got %v", lastChecked)
	}
	if item1.IsChecked() {
		t.Error("expected native item1 to be unchecked after second click")
	}
	chkVal, hasChk = engine.GetChecked("chk_initial_false")
	if !hasChk || chkVal {
		t.Errorf("GetChecked = (%v, %v), want (false, true)", chkVal, hasChk)
	}

	// 2. Initial true -> click -> false
	item2, ok := engine.GetItem("chk_initial_true")
	if !ok || item2 == nil {
		t.Fatal("item2 not found")
	}
	if !item2.IsChecked() {
		t.Error("expected item2 initially checked")
	}
	triggerClick(t, item2)
	if lastChecked == nil || *lastChecked != false {
		t.Fatalf("expected lastChecked == false, got %v", lastChecked)
	}
	if item2.IsChecked() {
		t.Error("expected item2 unchecked after click")
	}

	// 3. Disabled checkbox
	disItem, ok := engine.GetItem("chk_disabled")
	if !ok || disItem == nil {
		t.Fatal("chk_disabled not found")
	}
	prevCount := callCount
	triggerClick(t, disItem)
	if callCount != prevCount {
		t.Error("expected onClick NOT to be invoked on disabled checkbox")
	}
	if disItem.IsChecked() {
		t.Error("expected disabled checkbox to remain unchecked")
	}
}

// TestMenuEngine_Build_Submenu verifies recursive construction of submenus and nested ID indexing.
func TestMenuEngine_Build_Submenu(t *testing.T) {
	var (
		clickedID    string
		clickedCheck *bool
	)
	onClick := func(actionID string, checked *bool) {
		clickedID = actionID
		clickedCheck = checked
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				Text: config.StringPtr("Preferences"),
				Submenu: []config.MenuItem{
					{
						ID:   "sub_opt1",
						Text: config.StringPtr("Option 1"),
					},
					{
						ID:      "sub_chk",
						Text:    config.StringPtr("Enable Dark Mode"),
						Checked: config.BoolPtr(false),
					},
					{
						Text: config.StringPtr("Advanced"),
						Submenu: []config.MenuItem{
							{
								ID:   "deep_act",
								Text: config.StringPtr("Deep Action"),
							},
						},
					},
				},
			},
			{
				Text:     config.StringPtr("Disabled Submenu"),
				Disabled: true,
				Submenu: []config.MenuItem{
					{
						ID:   "dis_sub_item",
						Text: config.StringPtr("Inside Disabled"),
					},
				},
			},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 2 {
		t.Fatalf("expected 2 top-level items, got %d", count)
	}

	// Verify top-level submenu container
	prefItem := getMenuItemAt(t, menu, 0)
	if getItemType(t, prefItem) != systray.MenuItemSubmenu {
		t.Errorf("expected MenuItemSubmenu, got %v", getItemType(t, prefItem))
	}
	if prefItem.IsDisabled() {
		t.Error("expected Preferences submenu to be enabled")
	}

	// Verify disabled top-level submenu container
	disSubItem := getMenuItemAt(t, menu, 1)
	if !disSubItem.IsDisabled() {
		t.Error("expected Disabled Submenu container to be disabled")
	}

	// Verify nested items are indexed in engine
	opt1, ok := engine.GetItem("sub_opt1")
	if !ok || opt1 == nil {
		t.Fatal("sub_opt1 not found in engine")
	}
	triggerClick(t, opt1)
	if clickedID != "sub_opt1" {
		t.Errorf("clickedID = %q, want 'sub_opt1'", clickedID)
	}

	// Verify nested checkbox
	subChk, ok := engine.GetItem("sub_chk")
	if !ok || subChk == nil {
		t.Fatal("sub_chk not found in engine")
	}
	triggerClick(t, subChk)
	if clickedID != "sub_chk" || clickedCheck == nil || !*clickedCheck {
		t.Errorf("expected sub_chk checked=true, got id=%q check=%v", clickedID, clickedCheck)
	}

	// Verify deep action (2-level nesting)
	deepAct, ok := engine.GetItem("deep_act")
	if !ok || deepAct == nil {
		t.Fatal("deep_act not found in engine")
	}
	triggerClick(t, deepAct)
	if clickedID != "deep_act" {
		t.Errorf("clickedID = %q, want 'deep_act'", clickedID)
	}
}

// TestMenuEngine_Build_DisplayOnlyItem verifies items without ID or URL.
func TestMenuEngine_Build_DisplayOnlyItem(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				Text: config.StringPtr("Static Info"),
			},
			{
				Text:     config.StringPtr("Disabled Info"),
				Disabled: true,
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	menu, err := engine.Build()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count := getMenuCount(t, menu); count != 2 {
		t.Fatalf("expected 2 items, got %d", count)
	}

	item0 := getMenuItemAt(t, menu, 0)
	if getLabel(t, item0) != "Static Info" {
		t.Errorf("label = %q, want 'Static Info'", getLabel(t, item0))
	}
	if item0.IsDisabled() {
		t.Error("expected item0 to be enabled")
	}

	item1 := getMenuItemAt(t, menu, 1)
	if !item1.IsDisabled() {
		t.Error("expected item1 to be disabled")
	}
}

// TestMenuEngine_Build_RebuildResetsState verifies that consecutive Build calls cleanly reset state.
func TestMenuEngine_Build_RebuildResetsState(t *testing.T) {
	cfg1 := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "item_v1",
				Text: config.StringPtr("Version 1"),
			},
		},
	}

	engine := NewMenuEngine(cfg1, nil)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build 1 failed: %v", err)
	}
	if _, ok := engine.GetItem("item_v1"); !ok {
		t.Fatal("item_v1 should exist")
	}

	// Switch config and rebuild
	cfg2 := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "item_v2",
				Text: config.StringPtr("Version 2"),
			},
		},
	}
	engine.cfg = cfg2
	_, err = engine.Build()
	if err != nil {
		t.Fatalf("build 2 failed: %v", err)
	}
	if _, ok := engine.GetItem("item_v1"); ok {
		t.Error("item_v1 should have been cleared after rebuild")
	}
	if _, ok := engine.GetItem("item_v2"); !ok {
		t.Error("item_v2 should exist in rebuilt engine")
	}
}

// TestMenuEngine_Build_NilOnClick verifies that nil onClick callback does not cause panic.
func TestMenuEngine_Build_NilOnClick(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "act",
				Text: config.StringPtr("Action"),
			},
			{
				ID:      "chk",
				Text:    config.StringPtr("Checkbox"),
				Checked: config.BoolPtr(false),
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	actItem, _ := engine.GetItem("act")
	triggerClick(t, actItem) // Should not panic

	chkItem, _ := engine.GetItem("chk")
	triggerClick(t, chkItem) // Should not panic
	if !chkItem.IsChecked() {
		t.Error("checkbox should flip to true even with nil onClick")
	}
}

// TestMenuEngine_UpdateItem_Success verifies dynamic updates to text, checked, and disabled states.
func TestMenuEngine_UpdateItem_Success(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:      "target_item",
				Text:    config.StringPtr("Original Text"),
				Checked: config.BoolPtr(false),
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	item, ok := engine.GetItem("target_item")
	if !ok || item == nil {
		t.Fatal("target_item not found")
	}

	// 1. Update text only
	newText := "Updated Text"
	if err := engine.UpdateItem("target_item", &newText, nil, nil); err != nil {
		t.Fatalf("UpdateItem text failed: %v", err)
	}
	if got := getLabel(t, item); got != newText {
		t.Errorf("label = %q, want %q", got, newText)
	}

	// 2. Update checked only
	newChecked := true
	if err := engine.UpdateItem("target_item", nil, &newChecked, nil); err != nil {
		t.Fatalf("UpdateItem checked failed: %v", err)
	}
	if !item.IsChecked() {
		t.Error("expected native item to be checked")
	}
	if chk, ok := engine.GetChecked("target_item"); !ok || !chk {
		t.Errorf("GetChecked = (%v, %v), want (true, true)", chk, ok)
	}

	// 3. Update disabled only
	newDisabled := true
	if err := engine.UpdateItem("target_item", nil, nil, &newDisabled); err != nil {
		t.Fatalf("UpdateItem disabled failed: %v", err)
	}
	if !item.IsDisabled() {
		t.Error("expected native item to be disabled")
	}

	// 4. Update all three simultaneously
	allText := "All Updated"
	allChecked := false
	allDisabled := false
	if err := engine.UpdateItem("target_item", &allText, &allChecked, &allDisabled); err != nil {
		t.Fatalf("UpdateItem combined failed: %v", err)
	}
	if got := getLabel(t, item); got != allText {
		t.Errorf("label = %q, want %q", got, allText)
	}
	if item.IsChecked() {
		t.Error("expected item unchecked")
	}
	if item.IsDisabled() {
		t.Error("expected item enabled")
	}
	if chk, ok := engine.GetChecked("target_item"); !ok || chk {
		t.Errorf("GetChecked = (%v, %v), want (false, true)", chk, ok)
	}

	// 5. Update with all nils (noop)
	if err := engine.UpdateItem("target_item", nil, nil, nil); err != nil {
		t.Fatalf("UpdateItem all-nil failed: %v", err)
	}
	if got := getLabel(t, item); got != allText {
		t.Errorf("label changed unexpectedly: %q", got)
	}
}

// TestMenuEngine_UpdateItem_NotFoundAndNilEngine verifies ErrItemNotFound behavior.
func TestMenuEngine_UpdateItem_NotFoundAndNilEngine(t *testing.T) {
	// Nil engine
	var nilEngine *MenuEngine
	txt := "Hello"
	if err := nilEngine.UpdateItem("any", &txt, nil, nil); !errors.Is(err, ErrItemNotFound) {
		t.Errorf("expected ErrItemNotFound on nil engine, got %v", err)
	}

	// Valid engine, unknown ID
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu:    []config.MenuItem{},
	}
	engine := NewMenuEngine(cfg, nil)
	_, _ = engine.Build()
	if err := engine.UpdateItem("non_existent", &txt, nil, nil); !errors.Is(err, ErrItemNotFound) {
		t.Errorf("expected ErrItemNotFound on unknown id, got %v", err)
	}
}

// TestMenuEngine_SentinelErrors verifies the existence and error messages of sentinel errors.
func TestMenuEngine_SentinelErrors(t *testing.T) {
	if ErrItemNotFound == nil || ErrItemNotFound.Error() != "item not found" {
		t.Errorf("unexpected ErrItemNotFound: %v", ErrItemNotFound)
	}
	if ErrItemNotCheckable == nil || ErrItemNotCheckable.Error() != "item is not checkable" {
		t.Errorf("unexpected ErrItemNotCheckable: %v", ErrItemNotCheckable)
	}
}

// TestMenuEngine_UpdateItem_NotCheckable verifies that attempting to update checked state
// on non-checkable items returns ErrItemNotCheckable, and preserves existing item properties atomically.
func TestMenuEngine_UpdateItem_NotCheckable(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "plain_action",
				Text: config.StringPtr("Plain Action"),
			},
			{
				ID:      "checkable_item",
				Text:    config.StringPtr("Checkable Item"),
				Checked: config.BoolPtr(false),
			},
			{
				Text: config.StringPtr("Submenu"),
				Submenu: []config.MenuItem{
					{
						ID:   "sub_action",
						Text: config.StringPtr("Submenu Action"),
					},
					{
						ID:      "sub_checkbox",
						Text:    config.StringPtr("Submenu Checkbox"),
						Checked: config.BoolPtr(true),
					},
				},
			},
		},
	}

	engine := NewMenuEngine(cfg, nil)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	// 1. Updating checked on top-level plain action item must return ErrItemNotCheckable
	targetChecked := true
	err = engine.UpdateItem("plain_action", nil, &targetChecked, nil)
	if !errors.Is(err, ErrItemNotCheckable) {
		t.Fatalf("expected ErrItemNotCheckable, got %v", err)
	}

	// Verify atomicity: checked state query should return false, false
	if chk, ok := engine.GetChecked("plain_action"); ok || chk {
		t.Errorf("GetChecked on plain_action returned (%v, %v), want (false, false)", chk, ok)
	}

	// 2. Updating text + checked on plain action item: should fail before mutating label
	newText := "Mutated Text"
	err = engine.UpdateItem("plain_action", &newText, &targetChecked, nil)
	if !errors.Is(err, ErrItemNotCheckable) {
		t.Fatalf("expected ErrItemNotCheckable, got %v", err)
	}
	plainItem, ok := engine.GetItem("plain_action")
	if !ok || plainItem == nil {
		t.Fatal("plain_action not found")
	}
	if getLabel(t, plainItem) != "Plain Action" {
		t.Errorf("label mutated despite error: %q, want 'Plain Action'", getLabel(t, plainItem))
	}

	// 3. Updating only text or disabled on plain action item must succeed
	validText := "Updated Action Label"
	dis := true
	if err := engine.UpdateItem("plain_action", &validText, nil, &dis); err != nil {
		t.Fatalf("valid UpdateItem without checked failed: %v", err)
	}
	if getLabel(t, plainItem) != validText {
		t.Errorf("label = %q, want %q", getLabel(t, plainItem), validText)
	}
	if !plainItem.IsDisabled() {
		t.Error("expected plainItem to be disabled")
	}

	// 4. Updating checked on nested submenu plain action item must return ErrItemNotCheckable
	err = engine.UpdateItem("sub_action", nil, &targetChecked, nil)
	if !errors.Is(err, ErrItemNotCheckable) {
		t.Fatalf("expected ErrItemNotCheckable for sub_action, got %v", err)
	}

	// 5. Updating checked on checkable items (top-level and submenu) must succeed
	if err := engine.UpdateItem("checkable_item", nil, &targetChecked, nil); err != nil {
		t.Fatalf("UpdateItem checked on checkable_item failed: %v", err)
	}
	if chk, ok := engine.GetChecked("checkable_item"); !ok || !chk {
		t.Errorf("GetChecked checkable_item = (%v, %v), want (true, true)", chk, ok)
	}

	subChecked := false
	if err := engine.UpdateItem("sub_checkbox", nil, &subChecked, nil); err != nil {
		t.Fatalf("UpdateItem checked on sub_checkbox failed: %v", err)
	}
	if chk, ok := engine.GetChecked("sub_checkbox"); !ok || chk {
		t.Errorf("GetChecked sub_checkbox = (%v, %v), want (false, true)", chk, ok)
	}
}

// TestMenuEngine_UpdateItem_ToggleDisabled verifies that disabling via UpdateItem stops click callbacks,
// and re-enabling allows click callbacks again.
func TestMenuEngine_UpdateItem_ToggleDisabled(t *testing.T) {
	callCount := 0
	onClick := func(actionID string, checked *bool) {
		callCount++
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "toggle_act",
				Text: config.StringPtr("Toggle Action"),
			},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	item, _ := engine.GetItem("toggle_act")

	// Initially enabled: click works
	triggerClick(t, item)
	if callCount != 1 {
		t.Fatalf("callCount = %d, want 1", callCount)
	}

	// Disable via UpdateItem
	dis := true
	if err := engine.UpdateItem("toggle_act", nil, nil, &dis); err != nil {
		t.Fatalf("UpdateItem failed: %v", err)
	}
	triggerClick(t, item)
	if callCount != 1 {
		t.Errorf("click on disabled item should not increment callCount, got %d", callCount)
	}

	// Re-enable via UpdateItem
	en := false
	if err := engine.UpdateItem("toggle_act", nil, nil, &en); err != nil {
		t.Fatalf("UpdateItem failed: %v", err)
	}
	triggerClick(t, item)
	if callCount != 2 {
		t.Errorf("click after re-enable should increment callCount, got %d", callCount)
	}
}

// TestMenuEngine_GetItem_And_GetChecked_NilEngine verifies safe handling on nil receiver.
func TestMenuEngine_GetItem_And_GetChecked_NilEngine(t *testing.T) {
	var nilEngine *MenuEngine
	if item, ok := nilEngine.GetItem("any"); ok || item != nil {
		t.Errorf("GetItem on nil engine returned (%v, %v)", item, ok)
	}
	if chk, ok := nilEngine.GetChecked("any"); ok || chk {
		t.Errorf("GetChecked on nil engine returned (%v, %v)", chk, ok)
	}
}

// TestMenuEngine_NestedCallback_NoDeadlock verifies that calling UpdateItem or GetChecked
// inside onClick handler does not cause a deadlock.
func TestMenuEngine_NestedCallback_NoDeadlock(t *testing.T) {
	var engine *MenuEngine
	done := make(chan struct{})

	onClick := func(actionID string, checked *bool) {
		// Nested call to engine methods
		_ = engine.UpdateItem(actionID, config.StringPtr("Clicked"), nil, nil)
		_, _ = engine.GetChecked(actionID)
		_, _ = engine.GetItem(actionID)
		close(done)
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:      "nested_item",
				Text:    config.StringPtr("Click to Nest"),
				Checked: config.BoolPtr(false),
			},
		},
	}

	engine = NewMenuEngine(cfg, onClick)
	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	item, _ := engine.GetItem("nested_item")
	triggerClick(t, item)

	select {
	case <-done:
		// Success: no deadlock
	default:
		t.Fatal("deadlock or callback did not complete")
	}

	if getLabel(t, item) != "Clicked" {
		t.Errorf("label = %q, want 'Clicked'", getLabel(t, item))
	}
}

// TestMenuEngine_Concurrency exercises concurrent reads, updates, and clicks to ensure race-freedom.
func TestMenuEngine_Concurrency(t *testing.T) {
	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{
				ID:   "act_c1",
				Text: config.StringPtr("Concurrent Action 1"),
			},
			{
				ID:      "chk_c2",
				Text:    config.StringPtr("Concurrent Checkbox 2"),
				Checked: config.BoolPtr(false),
			},
		},
	}

	var mu sync.Mutex
	clickCounts := make(map[string]int)

	engine := NewMenuEngine(cfg, func(actionID string, checked *bool) {
		mu.Lock()
		clickCounts[actionID]++
		mu.Unlock()
	})

	_, err := engine.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}

	actItem, _ := engine.GetItem("act_c1")
	chkItem, _ := engine.GetItem("chk_c2")

	const goroutines = 20
	var wg sync.WaitGroup
	wg.Add(goroutines * 4)

	// Goroutine group 1: trigger clicks on actItem
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				triggerClick(t, actItem)
			}
		}()
	}

	// Goroutine group 2: trigger clicks on chkItem
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				triggerClick(t, chkItem)
			}
		}()
	}

	// Goroutine group 3: UpdateItem calls
	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				txt := "Updated"
				chk := (idx+j)%2 == 0
				dis := false
				_ = engine.UpdateItem("chk_c2", &txt, &chk, &dis)
			}
		}(i)
	}

	// Goroutine group 4: GetItem & GetChecked calls
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = engine.GetItem("chk_c2")
				_, _ = engine.GetChecked("chk_c2")
				_, _ = engine.GetItem("act_c1")
			}
		}()
	}

	wg.Wait()

	mu.Lock()
	totalClicks := clickCounts["act_c1"] + clickCounts["chk_c2"]
	mu.Unlock()

	if totalClicks == 0 {
		t.Error("expected non-zero click counts")
	}
}

// TestMenuEngine_TriggerLeftClick_DefaultFirstActionable 验证默认左键响应取顶层第一个可响应项，
// 跳过分割线、禁用项、纯展示项与子菜单容器（不递归进入子菜单）。
func TestMenuEngine_TriggerLeftClick_DefaultFirstActionable(t *testing.T) {
	for _, leftClick := range []string{"", config.LeftClickFirst} {
		t.Run("leftClick="+leftClick, func(t *testing.T) {
			var clickedID string
			var clickedCheck *bool
			callCount := 0
			onClick := func(actionID string, checked *bool) {
				clickedID = actionID
				clickedCheck = checked
				callCount++
			}

			cfg := &config.Config{
				Icon:      "test.png",
				Tooltip:   "Test",
				LeftClick: leftClick,
				Menu: []config.MenuItem{
					{Text: nil},
					{ID: "disabled-action", Text: config.StringPtr("Disabled"), Disabled: true},
					{Text: config.StringPtr("Display Only")},
					{
						Text: config.StringPtr("Submenu"),
						Submenu: []config.MenuItem{
							{ID: "nested-action", Text: config.StringPtr("Nested")},
						},
					},
					{ID: "first-action", Text: config.StringPtr("First Action")},
					{ID: "later-action", Text: config.StringPtr("Later Action")},
				},
			}

			engine := NewMenuEngine(cfg, onClick)
			if _, err := engine.Build(); err != nil {
				t.Fatalf("build failed: %v", err)
			}

			engine.TriggerLeftClick()
			if callCount != 1 {
				t.Fatalf("callCount = %d, want 1", callCount)
			}
			if clickedID != "first-action" {
				t.Errorf("clickedID = %q, want 'first-action'", clickedID)
			}
			if clickedCheck != nil {
				t.Errorf("expected nil checked for action item, got %v", *clickedCheck)
			}
		})
	}
}

// TestMenuEngine_TriggerLeftClick_DefaultFirstURL 验证默认第一个可响应项为 URL 项时
// 本地调起浏览器且不上报 IPC。
func TestMenuEngine_TriggerLeftClick_DefaultFirstURL(t *testing.T) {
	var launchedURL string
	restore := SetCommandRunner(func(name string, args ...string) error {
		if len(args) > 0 {
			launchedURL = args[len(args)-1]
		}
		return nil
	})
	defer restore()

	clickCount := 0
	onClick := func(actionID string, checked *bool) {
		clickCount++
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{Text: config.StringPtr("Disabled Link"), URL: "https://example.com/disabled", Disabled: true},
			{Text: config.StringPtr("Open Docs"), URL: "https://example.com/docs"},
			{ID: "later-action", Text: config.StringPtr("Later Action")},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	if _, err := engine.Build(); err != nil {
		t.Fatalf("build failed: %v", err)
	}

	engine.TriggerLeftClick()
	if launchedURL != "https://example.com/docs" {
		t.Errorf("launched URL = %q, want 'https://example.com/docs'", launchedURL)
	}
	if clickCount != 0 {
		t.Errorf("expected no IPC click callback for URL item, got %d", clickCount)
	}
}

// TestMenuEngine_TriggerLeftClick_DefaultFirstCheckbox 验证默认第一个可响应项为复选项时
// 本地翻转勾选态并上报最新状态。
func TestMenuEngine_TriggerLeftClick_DefaultFirstCheckbox(t *testing.T) {
	var clickedID string
	var clickedCheck *bool
	callCount := 0
	onClick := func(actionID string, checked *bool) {
		clickedID = actionID
		clickedCheck = checked
		callCount++
	}

	cfg := &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{ID: "disabled-action", Text: config.StringPtr("Disabled"), Disabled: true},
			{ID: "auto-start", Text: config.StringPtr("Auto Start"), Checked: config.BoolPtr(false)},
			{ID: "later-action", Text: config.StringPtr("Later Action")},
		},
	}

	engine := NewMenuEngine(cfg, onClick)
	if _, err := engine.Build(); err != nil {
		t.Fatalf("build failed: %v", err)
	}

	engine.TriggerLeftClick()
	if callCount != 1 {
		t.Fatalf("callCount = %d, want 1", callCount)
	}
	if clickedID != "auto-start" {
		t.Errorf("clickedID = %q, want 'auto-start'", clickedID)
	}
	if clickedCheck == nil || !*clickedCheck {
		t.Fatalf("expected checked=true, got %v", clickedCheck)
	}
	item, ok := engine.GetItem("auto-start")
	if !ok || item == nil {
		t.Fatal("auto-start item not found")
	}
	if !item.IsChecked() {
		t.Error("expected native checkbox to be checked after left click")
	}
	if chk, ok := engine.GetChecked("auto-start"); !ok || !chk {
		t.Errorf("GetChecked = (%v, %v), want (true, true)", chk, ok)
	}
}

// TestMenuEngine_TriggerLeftClick_ExplicitID 验证通过 id 指定左键目标（含嵌套项）。
func TestMenuEngine_TriggerLeftClick_ExplicitID(t *testing.T) {
	t.Run("nested action", func(t *testing.T) {
		var clickedID string
		callCount := 0
		cfg := &config.Config{
			Icon:      "test.png",
			Tooltip:   "Test",
			LeftClick: "nested-action",
			Menu: []config.MenuItem{
				{ID: "top-action", Text: config.StringPtr("Top")},
				{
					Text: config.StringPtr("Submenu"),
					Submenu: []config.MenuItem{
						{ID: "nested-action", Text: config.StringPtr("Nested")},
					},
				},
			},
		}
		engine := NewMenuEngine(cfg, func(actionID string, checked *bool) {
			clickedID = actionID
			callCount++
		})
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
		if callCount != 1 || clickedID != "nested-action" {
			t.Fatalf("callCount=%d clickedID=%q, want 1/'nested-action'", callCount, clickedID)
		}
	})

	t.Run("checkbox", func(t *testing.T) {
		var lastCheck *bool
		cfg := &config.Config{
			Icon:      "test.png",
			Tooltip:   "Test",
			LeftClick: "chk",
			Menu: []config.MenuItem{
				{ID: "chk", Text: config.StringPtr("Checkbox"), Checked: config.BoolPtr(false)},
				{ID: "other", Text: config.StringPtr("Other")},
			},
		}
		engine := NewMenuEngine(cfg, func(actionID string, checked *bool) {
			lastCheck = checked
		})
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
		if lastCheck == nil || !*lastCheck {
			t.Fatalf("expected checked=true, got %v", lastCheck)
		}
	})

	t.Run("disabled target is noop", func(t *testing.T) {
		callCount := 0
		cfg := &config.Config{
			Icon:      "test.png",
			Tooltip:   "Test",
			LeftClick: "disabled-action",
			Menu: []config.MenuItem{
				{ID: "disabled-action", Text: config.StringPtr("Disabled"), Disabled: true},
				{ID: "enabled-action", Text: config.StringPtr("Enabled")},
			},
		}
		engine := NewMenuEngine(cfg, func(actionID string, checked *bool) {
			callCount++
		})
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
		if callCount != 0 {
			t.Errorf("expected no click for disabled target, got %d", callCount)
		}
	})
}

// TestMenuEngine_TriggerLeftClick_NoneAndEmptyTargets 验证 none 配置、空菜单及全不可响应菜单均 no-op。
func TestMenuEngine_TriggerLeftClick_NoneAndEmptyTargets(t *testing.T) {
	t.Run("none disables response", func(t *testing.T) {
		callCount := 0
		cfg := &config.Config{
			Icon:      "test.png",
			Tooltip:   "Test",
			LeftClick: config.LeftClickNone,
			Menu: []config.MenuItem{
				{ID: "act", Text: config.StringPtr("Action")},
			},
		}
		engine := NewMenuEngine(cfg, func(actionID string, checked *bool) { callCount++ })
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
		if callCount != 0 {
			t.Errorf("expected no left-click response with none, got %d", callCount)
		}
	})

	t.Run("no actionable items", func(t *testing.T) {
		cfg := &config.Config{
			Icon:    "test.png",
			Tooltip: "Test",
			Menu: []config.MenuItem{
				{Text: nil},
				{Text: config.StringPtr("Display Only")},
				{
					Text: config.StringPtr("Submenu"),
					Submenu: []config.MenuItem{
						{ID: "nested", Text: config.StringPtr("Nested")},
					},
				},
				{ID: "disabled", Text: config.StringPtr("Disabled"), Disabled: true},
			},
		}
		engine := NewMenuEngine(cfg, func(actionID string, checked *bool) {
			t.Errorf("unexpected click callback for %q", actionID)
		})
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
	})

	t.Run("empty menu", func(t *testing.T) {
		cfg := &config.Config{
			Icon:    "test.png",
			Tooltip: "Test",
			Menu:    []config.MenuItem{},
		}
		engine := NewMenuEngine(cfg, nil)
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		engine.TriggerLeftClick()
	})

	t.Run("nil engine", func(t *testing.T) {
		var engine *MenuEngine
		engine.TriggerLeftClick()
	})
}

// TestMenuEngine_TriggerLeftClick_FollowsRuntimeDisabled 验证显式目标运行期被禁用后左键 no-op，
// 重新启用后恢复响应。
func TestMenuEngine_TriggerLeftClick_FollowsRuntimeDisabled(t *testing.T) {
	callCount := 0
	cfg := &config.Config{
		Icon:      "test.png",
		Tooltip:   "Test",
		LeftClick: "act",
		Menu: []config.MenuItem{
			{ID: "act", Text: config.StringPtr("Action")},
		},
	}
	engine := NewMenuEngine(cfg, func(actionID string, checked *bool) { callCount++ })
	if _, err := engine.Build(); err != nil {
		t.Fatalf("build failed: %v", err)
	}

	engine.TriggerLeftClick()
	if callCount != 1 {
		t.Fatalf("callCount = %d, want 1", callCount)
	}

	disabled := true
	if err := engine.UpdateItem("act", nil, nil, &disabled); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	engine.TriggerLeftClick()
	if callCount != 1 {
		t.Errorf("expected no response while disabled, got callCount=%d", callCount)
	}

	disabled = false
	if err := engine.UpdateItem("act", nil, nil, &disabled); err != nil {
		t.Fatalf("enable failed: %v", err)
	}
	engine.TriggerLeftClick()
	if callCount != 2 {
		t.Errorf("expected response after re-enable, got callCount=%d", callCount)
	}
}

// TestMenuEngine_TriggerLeftClick_RebuildResetsTarget 验证重复 Build 会按新配置重新解析左键目标。
func TestMenuEngine_TriggerLeftClick_RebuildResetsTarget(t *testing.T) {
	callCount := 0
	engine := NewMenuEngine(&config.Config{
		Icon:      "test.png",
		Tooltip:   "Test",
		LeftClick: config.LeftClickNone,
		Menu: []config.MenuItem{
			{ID: "act", Text: config.StringPtr("Action")},
		},
	}, func(actionID string, checked *bool) { callCount++ })
	if _, err := engine.Build(); err != nil {
		t.Fatalf("build 1 failed: %v", err)
	}
	engine.TriggerLeftClick()
	if callCount != 0 {
		t.Fatalf("expected no response with none, got %d", callCount)
	}

	engine.cfg = &config.Config{
		Icon:    "test.png",
		Tooltip: "Test",
		Menu: []config.MenuItem{
			{ID: "act", Text: config.StringPtr("Action")},
		},
	}
	if _, err := engine.Build(); err != nil {
		t.Fatalf("build 2 failed: %v", err)
	}
	engine.TriggerLeftClick()
	if callCount != 1 {
		t.Errorf("expected response after rebuild with default target, got %d", callCount)
	}
}

func getItemIcon(t *testing.T, item *systray.MenuItem) []byte {
	t.Helper()
	itemElem := reflect.ValueOf(item).Elem()
	implField := itemElem.FieldByName("impl")
	implPtr := reflect.NewAt(implField.Type(), unsafe.Pointer(implField.UnsafeAddr())).Elem()
	iconField := implPtr.Elem().FieldByName("Icon")
	iconVal := reflect.NewAt(iconField.Type(), unsafe.Pointer(iconField.UnsafeAddr())).Elem()
	return iconVal.Interface().([]byte)
}

func TestMenuEngine_StaticMenuItemIcon(t *testing.T) {
	subIcon := []byte("fake-sub-png")
	actIcon := []byte("fake-act-png")
	var missing []string

	engine := NewMenuEngine(&config.Config{
		Icon:    "tray.png",
		Tooltip: "App",
		Menu: []config.MenuItem{
			{
				Text: config.StringPtr("Syncthing"),
				Icon: "syncthing.png",
				Submenu: []config.MenuItem{
					{ID: "restart", Text: config.StringPtr("Restart"), Icon: "restart.png"},
					{ID: "missing", Text: config.StringPtr("Missing"), Icon: "nope.png"},
				},
			},
		},
	}, nil)
	engine.SetIconLoader(func(path string) ([]byte, error) {
		switch path {
		case "syncthing.png":
			return subIcon, nil
		case "restart.png":
			return actIcon, nil
		default:
			missing = append(missing, path)
			return nil, errors.New("not found")
		}
	})

	root, err := engine.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	subItem := getMenuItemAt(t, root, 0)
	if !bytes.Equal(getItemIcon(t, subItem), subIcon) {
		t.Errorf("submenu icon = %q, want %q", getItemIcon(t, subItem), subIcon)
	}
	restartItem, ok := engine.GetItem("restart")
	if !ok {
		t.Fatal("restart item not found")
	}
	if !bytes.Equal(getItemIcon(t, restartItem), actIcon) {
		t.Errorf("action icon = %q, want %q", getItemIcon(t, restartItem), actIcon)
	}
	missingItem, ok := engine.GetItem("missing")
	if !ok {
		t.Fatal("missing item not found")
	}
	if len(getItemIcon(t, missingItem)) != 0 {
		t.Errorf("expected empty icon for missing file, got %q", getItemIcon(t, missingItem))
	}
	if len(missing) != 1 || missing[0] != "nope.png" {
		t.Errorf("expected missing loader call for nope.png, got %v", missing)
	}
}
