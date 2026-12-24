//go:build darwin

package notify

import (
	"errors"
	"fmt"
	"runtime"
	"structs"
	"sync"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
)

const (
	// objcBlockHasCopyDispose 对应 Blocks ABI 的 BLOCK_HAS_COPY_DISPOSE，
	// 表示块描述符在 size 之后还带有 copy/dispose 辅助函数指针。
	objcBlockHasCopyDispose = 1 << 25
)

// objcBlockLayout 对应 Blocks ABI 的 Block_layout（不含捕获变量）。
type objcBlockLayout struct {
	_          structs.HostLayout
	isa        uintptr
	flags      uint32
	reserved   uint32
	invoke     uintptr
	descriptor *objcBlockDescriptor
}

// objcBlockDescriptor 对应带 BLOCK_HAS_COPY_DISPOSE 的 Block_descriptor。
// 本实现无需 copy_helper，仅借助 dispose 回调在块最终释放时清理上下文。
type objcBlockDescriptor struct {
	_        structs.HostLayout
	reserved uintptr
	size     uintptr
	copy     uintptr
	dispose  uintptr
}

// objcRuntime 封装通过 goffi 访问 Objective-C 运行时与 Foundation 所需的最小状态。
// 所有符号在首次加载后只读，可被并发调用方共享。
type objcRuntime struct {
	once sync.Once
	err  error

	libObjc unsafe.Pointer

	getClass     unsafe.Pointer
	selRegister  unsafe.Pointer
	msgSend      unsafe.Pointer
	blockCopy    unsafe.Pointer
	blockRelease unsafe.Pointer

	clsNSString          uintptr
	clsNSURL             uintptr
	clsNSArray           uintptr
	clsNSAutoreleasePool uintptr
	clsNSBundle          uintptr
	clsNSStackBlock      uintptr

	selAlloc            uintptr
	selInit             uintptr
	selRelease          uintptr
	selDrain            uintptr
	selStringWithUTF8   uintptr
	selFileURLWithPath  uintptr
	selArrayWithObject  uintptr
	selMainBundle       uintptr
	selBundleIdentifier uintptr
	selLocalizedDesc    uintptr
	selUTF8String       uintptr

	disposeInvoke uintptr
	blockDesc     objcBlockDescriptor
}

var objcRT objcRuntime

// loadObjcRuntime 惰性加载 Objective-C 运行时所需的库、符号、类与 selector。
func loadObjcRuntime() (*objcRuntime, error) {
	objcRT.once.Do(func() {
		objcRT.err = objcRT.load()
	})
	if objcRT.err != nil {
		return nil, objcRT.err
	}
	return &objcRT, nil
}

func (o *objcRuntime) load() error {
	var err error
	if o.libObjc, err = ffi.LoadLibrary("/usr/lib/libobjc.A.dylib"); err != nil {
		return fmt.Errorf("load libobjc: %w", err)
	}
	if _, err = ffi.LoadLibrary("/System/Library/Frameworks/Foundation.framework/Foundation"); err != nil {
		return fmt.Errorf("load Foundation: %w", err)
	}
	if _, err = ffi.LoadLibrary("/System/Library/Frameworks/UserNotifications.framework/UserNotifications"); err != nil {
		return fmt.Errorf("load UserNotifications: %w", err)
	}

	symbols := []struct {
		target *unsafe.Pointer
		name   string
	}{
		{&o.getClass, "objc_getClass"},
		{&o.selRegister, "sel_registerName"},
		{&o.msgSend, "objc_msgSend"},
		{&o.blockCopy, "_Block_copy"},
		{&o.blockRelease, "_Block_release"},
	}
	for _, sym := range symbols {
		fn, err := ffi.GetSymbol(o.libObjc, sym.name)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", sym.name, err)
		}
		*sym.target = fn
	}

	classes := []struct {
		target *uintptr
		name   string
	}{
		{&o.clsNSString, "NSString"},
		{&o.clsNSURL, "NSURL"},
		{&o.clsNSArray, "NSArray"},
		{&o.clsNSAutoreleasePool, "NSAutoreleasePool"},
		{&o.clsNSBundle, "NSBundle"},
		{&o.clsNSStackBlock, "__NSStackBlock__"},
	}
	for _, class := range classes {
		cls, err := o.lookupClass(class.name)
		if err != nil {
			return err
		}
		*class.target = cls
	}

	selectors := []struct {
		target *uintptr
		name   string
	}{
		{&o.selAlloc, "alloc"},
		{&o.selInit, "init"},
		{&o.selRelease, "release"},
		{&o.selDrain, "drain"},
		{&o.selStringWithUTF8, "stringWithUTF8String:"},
		{&o.selFileURLWithPath, "fileURLWithPath:"},
		{&o.selArrayWithObject, "arrayWithObject:"},
		{&o.selMainBundle, "mainBundle"},
		{&o.selBundleIdentifier, "bundleIdentifier"},
		{&o.selLocalizedDesc, "localizedDescription"},
		{&o.selUTF8String, "UTF8String"},
	}
	for _, sel := range selectors {
		selector, err := o.lookupSelector(sel.name)
		if err != nil {
			return err
		}
		*sel.target = selector
	}

	o.disposeInvoke = ffi.NewCallback(disposeObjcBlock)
	o.blockDesc = objcBlockDescriptor{
		size:    uintptr(unsafe.Sizeof(objcBlockLayout{})),
		dispose: o.disposeInvoke,
	}
	return nil
}

func (o *objcRuntime) lookupClass(name string) (uintptr, error) {
	cls, err := callCStringFunction(o.getClass, name)
	if err != nil {
		return 0, fmt.Errorf("objc_getClass(%q): %w", name, err)
	}
	if cls == 0 {
		return 0, fmt.Errorf("Objective-C class %q not found", name)
	}
	return cls, nil
}

func (o *objcRuntime) lookupSelector(name string) (uintptr, error) {
	sel, err := callCStringFunction(o.selRegister, name)
	if err != nil {
		return 0, fmt.Errorf("sel_registerName(%q): %w", name, err)
	}
	if sel == 0 {
		return 0, fmt.Errorf("Objective-C selector %q not found", name)
	}
	return sel, nil
}

// callCStringFunction 以 NUL 结尾的 C 字符串为唯一参数调用 C 函数。
// 通过 runtime.Pinner 将 Go 内存固定在堆上，避免调用期间因栈增长/GC 搬迁导致指针失效。
func callCStringFunction(fn unsafe.Pointer, arg string) (uintptr, error) {
	buf := make([]byte, len(arg)+1)
	copy(buf, arg)
	var pinner runtime.Pinner
	pinner.Pin(&buf[0])
	result, err := callCFunction(fn, types.PointerTypeDescriptor,
		[]*types.TypeDescriptor{types.PointerTypeDescriptor},
		[]uintptr{uintptr(unsafe.Pointer(&buf[0]))})
	pinner.Unpin()
	return result, err
}

func callCFunction(fn unsafe.Pointer, ret *types.TypeDescriptor, argTypes []*types.TypeDescriptor, args []uintptr) (uintptr, error) {
	var result uintptr
	var rvalue unsafe.Pointer
	if ret.Kind != types.VoidType {
		rvalue = unsafe.Pointer(&result)
	}
	if err := callFunction(fn, ret, argTypes, args, rvalue); err != nil {
		return 0, err
	}
	return result, nil
}

func callFunction(fn unsafe.Pointer, ret *types.TypeDescriptor, argTypes []*types.TypeDescriptor, args []uintptr, result unsafe.Pointer) error {
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, ret, argTypes); err != nil {
		return err
	}

	values := make([]uintptr, len(args))
	copy(values, args)
	argPtrs := make([]unsafe.Pointer, len(values))
	for i := range values {
		argPtrs[i] = unsafe.Pointer(&values[i])
	}

	if _, err := ffi.CallFunction(cif, fn, result, argPtrs); err != nil {
		return err
	}
	runtime.KeepAlive(values)
	runtime.KeepAlive(argPtrs)
	return nil
}

// sendMsg 调用 objc_msgSend(recv, sel, args...)，返回对象指针写入 result。
// argTypes 必须与 args 一一对应且表达真实 C 参数类型。
func (o *objcRuntime) sendMsg(recv, sel uintptr, ret *types.TypeDescriptor, argTypes []*types.TypeDescriptor, args []uintptr, result unsafe.Pointer) error {
	allTypes := make([]*types.TypeDescriptor, len(argTypes)+2)
	allTypes[0] = types.PointerTypeDescriptor
	allTypes[1] = types.PointerTypeDescriptor
	copy(allTypes[2:], argTypes)

	allArgs := make([]uintptr, len(args)+2)
	allArgs[0] = recv
	allArgs[1] = sel
	copy(allArgs[2:], args)

	if err := callFunction(o.msgSend, ret, allTypes, allArgs, result); err != nil {
		return fmt.Errorf("objc_msgSend: %w", err)
	}
	return nil
}

// sendIDs 调用参数全为指针/对象 id 的消息，并返回对象 id。
func (o *objcRuntime) sendIDs(recv, sel uintptr, args ...uintptr) (uintptr, error) {
	argTypes := make([]*types.TypeDescriptor, len(args))
	for i := range argTypes {
		argTypes[i] = types.PointerTypeDescriptor
	}
	var result uintptr
	if err := o.sendMsg(recv, sel, types.PointerTypeDescriptor, argTypes, args, unsafe.Pointer(&result)); err != nil {
		return 0, err
	}
	return result, nil
}

// sendVoidIDs 调用参数全为指针/对象 id 的 void 消息。
func (o *objcRuntime) sendVoidIDs(recv, sel uintptr, args ...uintptr) error {
	argTypes := make([]*types.TypeDescriptor, len(args))
	for i := range argTypes {
		argTypes[i] = types.PointerTypeDescriptor
	}
	return o.sendMsg(recv, sel, types.VoidTypeDescriptor, argTypes, args, nil)
}

// newString 创建 autoreleased 的 NSString，调用方需处于 autorelease pool 作用域内。
func (o *objcRuntime) newString(s string) (uintptr, error) {
	buf := make([]byte, len(s)+1)
	copy(buf, s)
	var pinner runtime.Pinner
	pinner.Pin(&buf[0])
	obj, err := o.sendIDs(o.clsNSString, o.selStringWithUTF8, uintptr(unsafe.Pointer(&buf[0])))
	pinner.Unpin()
	if err != nil {
		return 0, fmt.Errorf("create NSString: %w", err)
	}
	if obj == 0 {
		return 0, errors.New("NSString stringWithUTF8String: returned nil")
	}
	return obj, nil
}

// goString 读取 NSString 的 UTF-8 内容。
func (o *objcRuntime) goString(nsString uintptr) (string, error) {
	if nsString == 0 {
		return "", nil
	}
	var ptr unsafe.Pointer
	if err := o.sendMsg(nsString, o.selUTF8String, types.PointerTypeDescriptor, nil, nil, unsafe.Pointer(&ptr)); err != nil {
		return "", fmt.Errorf("read NSString UTF8String: %w", err)
	}
	if ptr == nil {
		return "", nil
	}
	return cString(ptr), nil
}

func cString(ptr unsafe.Pointer) string {
	n := 0
	for *(*byte)(unsafe.Add(ptr, n)) != 0 {
		n++
	}
	// UTF8String 返回的 C 缓冲区生命周期绑定在 NSString / autorelease pool 上，
	// 必须复制到 Go 内存后再返回。
	return string(unsafe.Slice((*byte)(ptr), n))
}

// currentBundleIdentifier 返回主 Bundle 的 CFBundleIdentifier；
// 未打包为 .app 的裸可执行文件返回空字符串。
func (o *objcRuntime) currentBundleIdentifier() (string, error) {
	bundle, err := o.sendIDs(o.clsNSBundle, o.selMainBundle)
	if err != nil {
		return "", fmt.Errorf("get main bundle: %w", err)
	}
	if bundle == 0 {
		return "", nil
	}
	identifier, err := o.sendIDs(bundle, o.selBundleIdentifier)
	if err != nil {
		return "", fmt.Errorf("get bundle identifier: %w", err)
	}
	if identifier == 0 {
		return "", nil
	}
	return o.goString(identifier)
}

// nsErrorDescription 渲染 NSError 的 localizedDescription，保证真实错误不会呈现为空字符串。
func (o *objcRuntime) nsErrorDescription(errObj uintptr) string {
	if errObj == 0 {
		return ""
	}
	desc, err := o.sendIDs(errObj, o.selLocalizedDesc)
	if err != nil || desc == 0 {
		return "unknown error"
	}
	text, err := o.goString(desc)
	if err != nil || text == "" {
		return "unknown error"
	}
	return text
}

// objcAutoreleasePool 表示一个 NSAutoreleasePool；必须在创建它的 OS 线程上 drain。
type objcAutoreleasePool struct {
	rt   *objcRuntime
	pool uintptr
}

func (o *objcRuntime) newAutoreleasePool() (*objcAutoreleasePool, error) {
	allocObj, err := o.sendIDs(o.clsNSAutoreleasePool, o.selAlloc)
	if err != nil {
		return nil, fmt.Errorf("allocate NSAutoreleasePool: %w", err)
	}
	if allocObj == 0 {
		return nil, errors.New("allocate NSAutoreleasePool: returned nil")
	}
	pool, err := o.sendIDs(allocObj, o.selInit)
	if err != nil {
		o.releaseObject(allocObj)
		return nil, fmt.Errorf("initialize NSAutoreleasePool: %w", err)
	}
	if pool == 0 {
		o.releaseObject(allocObj)
		return nil, errors.New("initialize NSAutoreleasePool: returned nil")
	}
	return &objcAutoreleasePool{rt: o, pool: pool}, nil
}

func (p *objcAutoreleasePool) drain() {
	if p == nil || p.pool == 0 {
		return
	}
	_ = p.rt.sendVoidIDs(p.pool, p.rt.selDrain)
	p.pool = 0
}

func (o *objcRuntime) releaseObject(obj uintptr) {
	if obj == 0 {
		return
	}
	_ = o.sendVoidIDs(obj, o.selRelease)
}

// liveObjcBlocks 关联已创建块（以 _Block_copy 后的堆块指针为键）与其 Go 上下文，
// 避免 Objective-C 持有块期间 Go 侧上下文被回收。
var liveObjcBlocks struct {
	mu       sync.Mutex
	contexts map[uintptr]any
}

func registerObjcBlock(block uintptr, ctx any) {
	liveObjcBlocks.mu.Lock()
	if liveObjcBlocks.contexts == nil {
		liveObjcBlocks.contexts = make(map[uintptr]any)
	}
	liveObjcBlocks.contexts[block] = ctx
	liveObjcBlocks.mu.Unlock()
}

func takeObjcBlockContext(block uintptr) (any, bool) {
	liveObjcBlocks.mu.Lock()
	defer liveObjcBlocks.mu.Unlock()
	ctx, ok := liveObjcBlocks.contexts[block]
	if ok {
		delete(liveObjcBlocks.contexts, block)
	}
	return ctx, ok
}

// forgetObjcBlock 仅移除 Go 侧上下文，不释放系统可能仍持有的块引用。
// 用于超时后丢弃迟到的回调；回调到达时因上下文未命中而被忽略。
func forgetObjcBlock(block uintptr) {
	liveObjcBlocks.mu.Lock()
	delete(liveObjcBlocks.contexts, block)
	liveObjcBlocks.mu.Unlock()
}

func disposeObjcBlock(block uintptr) {
	liveObjcBlocks.mu.Lock()
	delete(liveObjcBlocks.contexts, block)
	liveObjcBlocks.mu.Unlock()
}

// newBlock 把 Go 回调函数指针包装为堆上的 Objective-C block。
// 块本身不携带捕获变量，调用上下文通过 liveObjcBlocks 关联到堆块指针。
func (o *objcRuntime) newBlock(invoke uintptr, ctx any) (uintptr, error) {
	template := &objcBlockLayout{
		isa:        o.clsNSStackBlock,
		flags:      objcBlockHasCopyDispose,
		invoke:     invoke,
		descriptor: &o.blockDesc,
	}
	var pinner runtime.Pinner
	pinner.Pin(template)
	block, err := callCFunction(o.blockCopy, types.PointerTypeDescriptor,
		[]*types.TypeDescriptor{types.PointerTypeDescriptor},
		[]uintptr{uintptr(unsafe.Pointer(template))})
	pinner.Unpin()
	if err != nil {
		return 0, fmt.Errorf("_Block_copy: %w", err)
	}
	if block == 0 {
		return 0, errors.New("_Block_copy returned NULL")
	}
	registerObjcBlock(block, ctx)
	return block, nil
}

func (o *objcRuntime) releaseBlock(block uintptr) {
	if block == 0 {
		return
	}
	_, _ = callCFunction(o.blockRelease, types.VoidTypeDescriptor,
		[]*types.TypeDescriptor{types.PointerTypeDescriptor},
		[]uintptr{block})
}

// abortBlock 丢弃尚未交给 Objective-C 的块上下文并释放本侧持有的块引用。
func (o *objcRuntime) abortBlock(block uintptr) {
	takeObjcBlockContext(block)
	o.releaseBlock(block)
}
