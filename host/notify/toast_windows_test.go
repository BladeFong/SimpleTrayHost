//go:build windows

package notify

import (
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"simple-tray-host/ipc"
)

type recordingNotifier struct {
	called int
	msg    ipc.NotifyMsg
}

func (r *recordingNotifier) Show(msg ipc.NotifyMsg) error {
	r.called++
	r.msg = msg
	return nil
}

// toastSpyNotifier 是并发安全的 Notifier 测试替身，记录 Show / Close 调用供断言。
type toastSpyNotifier struct {
	mu       sync.Mutex
	shows    []ipc.NotifyMsg
	showErr  error
	closes   int
	closeErr error
}

func (s *toastSpyNotifier) Show(msg ipc.NotifyMsg) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shows = append(s.shows, msg)
	return s.showErr
}

// Close 实现 io.Closer。
func (s *toastSpyNotifier) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closes++
	return s.closeErr
}

func (s *toastSpyNotifier) ShowCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.shows)
}

func (s *toastSpyNotifier) LastShow() (ipc.NotifyMsg, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.shows) == 0 {
		return ipc.NotifyMsg{}, false
	}
	return s.shows[len(s.shows)-1], true
}

func (s *toastSpyNotifier) CloseCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closes
}

// toastVoidCloseNotifier 只提供无返回值的 Close()，用于覆盖非 io.Closer 的级联分支。
type toastVoidCloseNotifier struct {
	toastSpyNotifier
}

func (n *toastVoidCloseNotifier) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closes++
}

var (
	_ Notifier             = (*toastSpyNotifier)(nil)
	_ io.Closer            = (*toastSpyNotifier)(nil)
	_ Notifier             = (*toastVoidCloseNotifier)(nil)
	_ interface{ Close() } = (*toastVoidCloseNotifier)(nil)
)

func TestDefaultNotifier_AUMIDSelection(t *testing.T) {
	classicCases := []struct {
		name string
		args []string
	}{
		{"未传参数", nil},
		{"空字符串", []string{""}},
		{"纯空格", []string{"   "}},
		{"制表符与换行", []string{"\t\r\n "}},
	}
	for _, tc := range classicCases {
		t.Run("classic/"+tc.name, func(t *testing.T) {
			n := DefaultNotifier(tc.args...)
			if _, ok := n.(*WindowsNotifier); !ok {
				t.Fatalf("DefaultNotifier(%q) = %T, want *WindowsNotifier", tc.args, n)
			}
		})
	}

	toastCases := []struct {
		name  string
		aumid string
		want  string
	}{
		{"非空 AUMID", "com.example.SimpleTrayHost", "com.example.SimpleTrayHost"},
		{"首尾空格被裁剪", "  com.example.SimpleTrayHost  ", "com.example.SimpleTrayHost"},
		{"混合空白字符被裁剪", "\t com.example.SimpleTrayHost\r\n", "com.example.SimpleTrayHost"},
	}
	for _, tc := range toastCases {
		t.Run("toast/"+tc.name, func(t *testing.T) {
			n := DefaultNotifier(tc.aumid)
			toast, ok := n.(*WindowsToastNotifier)
			if !ok {
				t.Fatalf("DefaultNotifier(%q) = %T, want *WindowsToastNotifier", tc.aumid, n)
			}
			if toast.aumid != tc.want {
				t.Fatalf("aumid = %q, want trimmed value %q", toast.aumid, tc.want)
			}
			if _, ok := toast.fallback.(*WindowsNotifier); !ok {
				t.Fatalf("fallback = %T, want *WindowsNotifier", toast.fallback)
			}
			if toast.show == nil {
				t.Fatal("show 未绑定 WinRT 发射函数")
			}
		})
	}
}

func TestWindowsToastNotifier_FallsBackOnWinRTError(t *testing.T) {
	fallback := &recordingNotifier{}
	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: fallback,
		show: func(aumid, xml, tag, group string, _ *time.Time) error {
			return errors.New("simulated WinRT failure")
		},
	}
	msg := ipc.NotifyMsg{ID: "n1", Title: "Title", Body: "Body"}
	if err := toast.Show(msg); err != nil {
		t.Fatalf("Show returned error: %v", err)
	}
	if fallback.called != 1 {
		t.Fatalf("fallback called %d times, want 1", fallback.called)
	}
	if fallback.msg.ID != "n1" {
		t.Fatalf("fallback msg ID = %q, want n1", fallback.msg.ID)
	}
}

func TestWindowsToastNotifier_DoesNotFallbackOnSuccess(t *testing.T) {
	fallback := &recordingNotifier{}
	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: fallback,
		show: func(aumid, xml, tag, group string, _ *time.Time) error {
			return nil
		},
	}
	if err := toast.Show(ipc.NotifyMsg{ID: "n1", Title: "T", Body: "B"}); err != nil {
		t.Fatalf("Show returned error: %v", err)
	}
	if fallback.called != 0 {
		t.Fatalf("fallback called %d times, want 0", fallback.called)
	}
}

func TestBuildToastXML(t *testing.T) {
	msg := ipc.NotifyMsg{
		ID:      "id-1",
		Title:   `A & B <tag>`,
		Body:    `Body "quoted"`,
		Icon:    `C:\icons\sender.png`,
		Urgency: "critical",
		Timeout: ipc.IntPtr(0),
	}
	got := buildToastXML(msg, toastImageSource(msg.Icon))
	for _, want := range []string{
		`scenario="urgent"`,
		`duration="long"`,
		`A &amp; B &lt;tag&gt;`,
		`Body &#34;quoted&#34;`,
		`placement="appLogoOverride"`,
		`file:///C:/icons/sender.png`,
		`<audio loop="true"/>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("toast XML missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<text>`) {
		t.Fatalf("toast XML missing text element:\n%s", got)
	}
	if got := toastImageSource(`C:\icons\a b.png`); got != "file:///C:/icons/a%20b.png" {
		t.Fatalf("toastImageSource() = %q, want escaped file URI", got)
	}
}

func TestBuildToastXML_NoIconAndLowUrgency(t *testing.T) {
	got := buildToastXML(ipc.NotifyMsg{Title: "T", Body: "B", Urgency: "low"}, "")
	if strings.Contains(got, "<image") {
		t.Fatalf("unexpected image element: %s", got)
	}
	if !strings.Contains(got, `<audio silent="true"/>`) {
		t.Fatalf("expected silent audio: %s", got)
	}
}

func TestWindowsToastNotifier_Close(t *testing.T) {
	closeErr := errors.New("close failed")
	closer := &toastSpyNotifier{closeErr: closeErr}
	voidCloser := &toastVoidCloseNotifier{}
	plain := &toastSpyNotifier{}

	if _, ok := interface{}(voidCloser).(io.Closer); ok {
		t.Fatal("测试夹具 toastVoidCloseNotifier 不应满足 io.Closer")
	}

	cases := []struct {
		name          string
		toast         *WindowsToastNotifier
		wantErr       error
		wantClosedSpy toastCloseCounter
	}{
		{"级联到 io.Closer 并透传其错误", &WindowsToastNotifier{fallback: closer}, closeErr, closer},
		{"级联到无返回值的 Close()", &WindowsToastNotifier{fallback: voidCloser}, nil, voidCloser},
		{"fallback 未实现 Close 时安全返回", &WindowsToastNotifier{fallback: plain}, nil, nil},
		{"nil fallback 安全返回", &WindowsToastNotifier{}, nil, nil},
		{"nil 接收器安全返回", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 重复 Close 不得 panic：资源释放的幂等性由 fallback 自身保证。
			for call := 1; call <= 2; call++ {
				if err := tc.toast.Close(); !errors.Is(err, tc.wantErr) {
					t.Errorf("第 %d 次 Close() = %v, want %v", call, err, tc.wantErr)
				}
			}
			if tc.wantClosedSpy != nil && tc.wantClosedSpy.CloseCount() < 1 {
				t.Error("fallback.Close() 未被调用")
			}
		})
	}
}

// toastCloseCounter 由需要断言 Close 调用的测试替身实现。
type toastCloseCounter interface {
	CloseCount() int
}

// TestDispatcher_ClosesToastFallback 验证 Dispatcher 持有 Toast 通知器时，
// 派发失败走回退、Close 级联释放回退通知器资源。
func TestDispatcher_ClosesToastFallback(t *testing.T) {
	fallback := &toastSpyNotifier{}
	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: fallback,
		show: func(aumid, xml, tag, group string, _ *time.Time) error {
			return errors.New("simulated WinRT failure")
		},
	}
	d := NewDispatcher(toast, nil, nil)
	d.Post(ipc.NotifyMsg{ID: "n1", Title: "T", Body: "B"})
	d.Close()

	if fallback.ShowCount() != 1 {
		t.Fatalf("fallback called %d times, want 1", fallback.ShowCount())
	}
	if msg, ok := fallback.LastShow(); !ok || msg.ID != "n1" {
		t.Fatalf("fallback msg = %+v (ok=%v), want ID n1", msg, ok)
	}
	if fallback.CloseCount() != 1 {
		t.Fatalf("fallback.Close() called %d times, want 1", fallback.CloseCount())
	}
}

// toastTestTagMaxUnits 是宿主归一化后的 Tag 上限：平台自 15063 起允许 64 码元，但
// 恰好 64 码元时 get_Tag 返回 E_INVALIDARG（put 成功但无法完整回读），宿主预留 1 个码元。
const toastTestTagMaxUnits = 63

func TestNormalizeToastTag(t *testing.T) {
	const maxUnits = toastTestTagMaxUnits
	const emoji = "😀" // 每个占 2 个 UTF-16 码元

	// 上限以内：原样保留
	keep := []struct {
		name string
		id   string
	}{
		{"空 ID", ""},
		{"ASCII 恰好 63 码元", strings.Repeat("a", maxUnits)},
		{"BMP 中文恰好 63 码元", strings.Repeat("中", maxUnits)},
		{"代理对 62 码元未超限", strings.Repeat(emoji, maxUnits/2)},
		{"BMP 与代理对混合恰好 63 码元", strings.Repeat("a", maxUnits-2) + emoji},
	}
	for _, tc := range keep {
		t.Run("keep/"+tc.name, func(t *testing.T) {
			if got := normalizeToastTag(tc.id); got != tc.id {
				t.Fatalf("normalizeToastTag(%q) = %q, want unchanged", tc.id, got)
			}
		})
	}

	// 超过上限：截断并追加稳定哈希后缀
	truncate := []struct {
		name string
		id   string
	}{
		{"ASCII 恰好 64 码元（平台异常边界，须截断）", strings.Repeat("a", maxUnits+1)},
		{"ASCII 远超限", strings.Repeat("a", 200)},
		{"中文恰好 64 码元（平台异常边界，须截断）", strings.Repeat("中", maxUnits+1)},
		{"代理对恰好 64 码元（平台异常边界，须截断）", strings.Repeat(emoji, (maxUnits+1)/2)},
		{"代理对超限", strings.Repeat(emoji, 33)},
		{"代理对跨越截断预算", strings.Repeat("a", 24) + strings.Repeat(emoji, 21)},
		{"中文后接代理对", strings.Repeat("中", 45) + strings.Repeat(emoji, 10)},
	}
	for _, tc := range truncate {
		t.Run("truncate/"+tc.name, func(t *testing.T) {
			got := normalizeToastTag(tc.id)
			if got == tc.id {
				t.Fatal("超限 ID 未被截断")
			}
			if units := len(utf16.Encode([]rune(got))); units > maxUnits {
				t.Errorf("归一化后 Tag 占 %d 个 UTF-16 码元, want <= %d", units, maxUnits)
			}
			// 输入不含 U+FFFD，输出出现即说明代理对被拆开
			if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
				t.Errorf("归一化结果不是完整的 UTF-8 字符序列: %q", got)
			}
			// 后缀格式：- 加 16 位十六进制（SHA-256 前 8 字节）
			const suffixLen = 1 + 16
			if len(got) <= suffixLen {
				t.Fatalf("归一化结果 %q 过短", got)
			}
			prefix, suffix := got[:len(got)-suffixLen], got[len(got)-suffixLen:]
			if suffix[0] != '-' {
				t.Errorf("后缀应以 - 开头: %q", suffix)
			}
			if raw, err := hex.DecodeString(suffix[1:]); err != nil || len(raw) != 8 {
				t.Errorf("后缀 %q 不是 16 位十六进制: %v", suffix[1:], err)
			}
			if prefix == "" || !strings.HasPrefix(tc.id, prefix) {
				t.Errorf("前缀 %q 必须是原 ID 的完整字符前缀", prefix)
			}
			if again := normalizeToastTag(tc.id); again != got {
				t.Errorf("同一 ID 映射不稳定: %q vs %q", got, again)
			}
		})
	}

	// 同前缀、不同长度的 ID 不得碰撞；未超限的同前缀 ID 也不得与归一化结果碰撞
	t.Run("同前缀不同长度 ID 不碰撞", func(t *testing.T) {
		seen := map[string]string{}
		for _, id := range []string{
			strings.Repeat("a", maxUnits),
			strings.Repeat("a", maxUnits+1),
			strings.Repeat("a", maxUnits+2),
			strings.Repeat("a", 100),
			strings.Repeat("a", 47) + "x" + strings.Repeat("a", 20),
		} {
			tag := normalizeToastTag(id)
			if other, ok := seen[tag]; ok {
				t.Errorf("ID %q 与 %q 映射到同一 Tag %q", other, id, tag)
			}
			seen[tag] = id
		}
	})
}

func TestWindowsToastNotifier_ShowPassesPayloadToWinRT(t *testing.T) {
	type winRTCall struct {
		aumid, xml, tag, group string
	}
	var calls []winRTCall
	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: &toastSpyNotifier{},
		show: func(aumid, xml, tag, group string, _ *time.Time) error {
			calls = append(calls, winRTCall{aumid, xml, tag, group})
			return nil
		},
	}
	msg := ipc.NotifyMsg{ID: "n1", Title: "A & B <tag>", Body: "正文 😀", Icon: `C:\icons\a b.png`}
	if err := toast.Show(msg); err != nil {
		t.Fatalf("Show returned error: %v", err)
	}
	// 空 ID：WinRT 拒绝空 Tag，必须生成非空且互不相同的 Tag
	for i := 0; i < 2; i++ {
		if err := toast.Show(ipc.NotifyMsg{Title: "无 ID"}); err != nil {
			t.Fatalf("Show(empty ID) returned error: %v", err)
		}
	}
	// 超长 ID：传入 WinRT 的 Tag 必须是归一化结果
	longID := strings.Repeat("id-", 30)
	if err := toast.Show(ipc.NotifyMsg{ID: longID, Title: "超长"}); err != nil {
		t.Fatalf("Show(long ID) returned error: %v", err)
	}

	if len(calls) != 4 {
		t.Fatalf("WinRT called %d times, want 4", len(calls))
	}
	first := calls[0]
	if first.aumid != "com.example.SimpleTrayHost" {
		t.Errorf("aumid passed to WinRT = %q, want trimmed AUMID", first.aumid)
	}
	if first.tag != "n1" {
		t.Errorf("tag passed to WinRT = %q, want n1", first.tag)
	}
	for i, c := range calls {
		if c.aumid != first.aumid {
			t.Errorf("call %d: aumid = %q, want %q", i, c.aumid, first.aumid)
		}
		// WinRT 以 Tag+Group 识别同一条通知：Group 必须非空且跨调用稳定
		if c.group == "" || c.group != first.group {
			t.Errorf("call %d: group = %q, want non-empty and stable (%q)", i, c.group, first.group)
		}
		if c.tag == "" {
			t.Errorf("call %d: tag 为空", i)
		}
	}
	if !strings.Contains(first.xml, `<text>A &amp; B &lt;tag&gt;</text>`) {
		t.Errorf("Toast XML 标题未转义:\n%s", first.xml)
	}
	if !strings.Contains(first.xml, "正文 😀") {
		t.Errorf("Toast XML 正文缺失:\n%s", first.xml)
	}
	if !strings.Contains(first.xml, `src="file:///C:/icons/a%20b.png"`) {
		t.Errorf("Toast XML 图片 URI 缺失:\n%s", first.xml)
	}
	if calls[1].tag == calls[2].tag {
		t.Errorf("空 ID 生成的 Tag 必须唯一: %q", calls[1].tag)
	}
	if want := normalizeToastTag(longID); calls[3].tag != want {
		t.Errorf("超长 ID 的 Tag = %q, want normalized %q", calls[3].tag, want)
	}
	if units := len(utf16.Encode([]rune(calls[3].tag))); units > toastTestTagMaxUnits {
		t.Errorf("超长 ID 的 Tag 占 %d 个 UTF-16 码元, want <= %d", units, toastTestTagMaxUnits)
	}
}

func TestWindowsToastNotifier_ExpireAfter(t *testing.T) {
	fixedNow := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	deadline := toastExpirationDeadline(ipc.IntPtr(60000), fixedNow)
	if deadline == nil {
		t.Fatal("positive expireAfter 应产生过期时间")
	}
	want := fixedNow.Add(60 * time.Second)
	if !deadline.Equal(want) {
		t.Errorf("expireAfter 60000ms deadline = %v, want %v", *deadline, want)
	}
	for _, tc := range []struct {
		name string
		val  *int
	}{
		{"nil 不设置", nil},
		{"0 不设置", ipc.IntPtr(0)},
	} {
		if got := toastExpirationDeadline(tc.val, fixedNow); got != nil {
			t.Errorf("%s: deadline = %v, want nil", tc.name, *got)
		}
	}

	var gotDeadlines []*time.Time
	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: &toastSpyNotifier{},
		show: func(aumid, xml, tag, group string, expireAt *time.Time) error {
			gotDeadlines = append(gotDeadlines, expireAt)
			return nil
		},
	}
	before := time.Now()
	if err := toast.Show(ipc.NotifyMsg{ID: "ea-1", Title: "T", Body: "B", ExpireAfter: ipc.IntPtr(60000)}); err != nil {
		t.Fatalf("Show(expireAfter) returned error: %v", err)
	}
	after := time.Now()
	if err := toast.Show(ipc.NotifyMsg{ID: "ea-0", Title: "T", Body: "B", ExpireAfter: ipc.IntPtr(0)}); err != nil {
		t.Fatalf("Show(expireAfter=0) returned error: %v", err)
	}
	if err := toast.Show(ipc.NotifyMsg{ID: "ea-nil", Title: "T", Body: "B"}); err != nil {
		t.Fatalf("Show(no expireAfter) returned error: %v", err)
	}
	if len(gotDeadlines) != 3 {
		t.Fatalf("WinRT called %d times, want 3", len(gotDeadlines))
	}
	if gotDeadlines[0] == nil {
		t.Fatal("正数 expireAfter 未传递给 WinRT")
	}
	earliest := before.Add(60 * time.Second)
	latest := after.Add(60 * time.Second)
	if gotDeadlines[0].Before(earliest) || gotDeadlines[0].After(latest) {
		t.Errorf("deadline = %v, want within [%v, %v]", *gotDeadlines[0], earliest, latest)
	}
	if gotDeadlines[1] != nil || gotDeadlines[2] != nil {
		t.Errorf("0/省略 expireAfter 应传 nil, got %v and %v", gotDeadlines[1], gotDeadlines[2])
	}
}

func TestWindowsToastNotifier_ShowGuards(t *testing.T) {
	msg := ipc.NotifyMsg{ID: "n1", Title: "T", Body: "B"}

	t.Run("空白 AUMID 直接走经典通知且不触碰 WinRT", func(t *testing.T) {
		classicErr := errors.New("classic failed")
		fallback := &toastSpyNotifier{showErr: classicErr}
		toast := &WindowsToastNotifier{
			aumid:    " \t ",
			fallback: fallback,
			show: func(aumid, xml, tag, group string, _ *time.Time) error {
				t.Errorf("空白 AUMID 不应调用 WinRT (aumid=%q)", aumid)
				return nil
			},
		}
		if err := toast.Show(msg); !errors.Is(err, classicErr) {
			t.Fatalf("Show returned %v, want classic notifier error", err)
		}
		if fallback.ShowCount() != 1 {
			t.Fatalf("fallback called %d times, want 1", fallback.ShowCount())
		}
	})

	// 以下分支最终落到默认经典通知器：注册托盘处理器承接，
	// 避免在测试进程内创建真实的 Win32 通知窗口与托盘图标。
	var handled []ipc.NotifyMsg
	prev := GetTrayHandler()
	RegisterTrayHandler(func(m ipc.NotifyMsg) error {
		handled = append(handled, m)
		return nil
	})
	t.Cleanup(func() { RegisterTrayHandler(prev) })

	expectHandled := func(t *testing.T) {
		t.Helper()
		if len(handled) != 1 || handled[0].ID != "n1" {
			t.Fatalf("classic notifier handled = %+v, want single message with ID n1", handled)
		}
	}

	t.Run("fallback 为 nil 时失败回退到默认经典通知器", func(t *testing.T) {
		handled = nil
		toast := &WindowsToastNotifier{
			aumid: "com.example.SimpleTrayHost",
			show: func(aumid, xml, tag, group string, _ *time.Time) error {
				return errors.New("simulated WinRT failure")
			},
		}
		if err := toast.Show(msg); err != nil {
			t.Fatalf("Show returned error: %v", err)
		}
		expectHandled(t)
	})

	t.Run("nil 接收器直接走默认经典通知器", func(t *testing.T) {
		handled = nil
		var toast *WindowsToastNotifier
		if err := toast.Show(msg); err != nil {
			t.Fatalf("Show returned error: %v", err)
		}
		expectHandled(t)
	})
}

func TestWindowsToastNotifier_ConcurrentShow(t *testing.T) {
	const workers, perWorker = 8, 25
	fallback := &toastSpyNotifier{}
	var winRTCalls, failures atomic.Int32
	var mu sync.Mutex
	tags := map[string]int{}

	toast := &WindowsToastNotifier{
		aumid:    "com.example.SimpleTrayHost",
		fallback: fallback,
		show: func(aumid, xml, tag, group string, _ *time.Time) error {
			mu.Lock()
			tags[tag]++
			mu.Unlock()
			if winRTCalls.Add(1)%2 == 1 {
				failures.Add(1)
				return errors.New("simulated WinRT failure")
			}
			return nil
		},
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < perWorker; i++ {
				_ = toast.Show(ipc.NotifyMsg{Title: "并发", Body: "B"})
			}
		}()
	}
	close(start)
	wg.Wait()

	total := workers * perWorker
	if got := int(winRTCalls.Load()); got != total {
		t.Errorf("WinRT called %d times, want %d", got, total)
	}
	if got, want := fallback.ShowCount(), int(failures.Load()); got != want {
		t.Errorf("fallback called %d times, want %d（每次 WinRT 失败恰好回退一次）", got, want)
	}
	// 并发生成的 Tag 必须唯一，否则 WinRT 会以后到的通知替换先到的
	if len(tags) != total {
		t.Errorf("%d 次调用仅产生 %d 个不同 Tag", total, len(tags))
	}
}

func TestBuildToastXML_DurationBoundary(t *testing.T) {
	cases := []struct {
		name    string
		timeout *int
		want    string
	}{
		{"nil 默认 short", nil, "short"},
		{"1ms 为 short", ipc.IntPtr(1), "short"},
		{"4999ms 为 short", ipc.IntPtr(4999), "short"},
		{"5000ms 仍为 short", ipc.IntPtr(5000), "short"},
		{"5001ms 为 long", ipc.IntPtr(5001), "long"},
		{"0 表示常驻映射为 long", ipc.IntPtr(0), "long"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := decodeToastXML(t, buildToastXML(ipc.NotifyMsg{Title: "T", Body: "B", Timeout: tc.timeout}, ""))
			if doc.Duration != tc.want {
				t.Errorf("duration = %q, want %q", doc.Duration, tc.want)
			}
		})
	}
}

type toastXMLImage struct {
	Placement string `xml:"placement,attr"`
	Src       string `xml:"src,attr"`
}

type toastXMLAudio struct {
	Silent string `xml:"silent,attr"`
	Loop   string `xml:"loop,attr"`
}

type toastXMLDocument struct {
	XMLName  xml.Name `xml:"toast"`
	Duration string   `xml:"duration,attr"`
	Scenario string   `xml:"scenario,attr"`
	Visual   struct {
		Binding struct {
			Template string         `xml:"template,attr"`
			Texts    []string       `xml:"text"`
			Image    *toastXMLImage `xml:"image"`
		} `xml:"binding"`
	} `xml:"visual"`
	Audio *toastXMLAudio `xml:"audio"`
}

// decodeToastXML 严格解析 Toast XML，并要求根元素闭合后不再有多余内容。
func decodeToastXML(t *testing.T, raw string) toastXMLDocument {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(raw))
	var doc toastXMLDocument
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("Toast XML 不是以 <toast> 为根的合法 XML: %v\n%s", err, raw)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Errorf("Toast XML 根元素闭合后存在多余内容: %v\n%s", err, raw)
	}
	return doc
}

func TestBuildToastXML_Structure(t *testing.T) {
	const iconSrc = "file:///C:/icons/a%20b.png"
	cases := []struct {
		name         string
		msg          ipc.NotifyMsg
		iconSrc      string
		wantDuration string
		wantScenario string
		wantAudio    *toastXMLAudio
		wantImage    *toastXMLImage
	}{
		{
			name:         "默认：短时长、无 scenario、无 audio、无图片",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B"},
			wantDuration: "short",
		},
		{
			name:         "normal urgency 不产生 scenario 与 audio",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B", Urgency: "Normal"},
			wantDuration: "short",
		},
		{
			name:         "critical 大小写不敏感并映射 urgent 与循环音频",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B", Urgency: "Critical", Timeout: ipc.IntPtr(0)},
			wantDuration: "long",
			wantScenario: "urgent",
			wantAudio:    &toastXMLAudio{Loop: "true"},
		},
		{
			name:         "low 大小写不敏感并映射静音音频",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B", Urgency: "LOW"},
			wantDuration: "short",
			wantAudio:    &toastXMLAudio{Silent: "true"},
		},
		{
			name:         "图片元素位于 binding 内",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B", Icon: `C:\icons\a b.png`},
			iconSrc:      iconSrc,
			wantDuration: "short",
			wantImage:    &toastXMLImage{Placement: "appLogoOverride", Src: iconSrc},
		},
		{
			name:         "仅 iconSrc 决定是否输出图片元素",
			msg:          ipc.NotifyMsg{Title: "T", Body: "B", Icon: `C:\icons\a b.png`},
			wantDuration: "short",
		},
		{
			name: "Emoji、组合字符与 XML 特殊字符完整闭合",
			msg: ipc.NotifyMsg{
				Title:   "🎉 恭喜 <b>&\"'</b> 😀🇨🇳 👍🏽 e\u0301",
				Body:    "第一行\r\n第二行\tTab & <tag>",
				Urgency: "critical",
			},
			wantDuration: "short",
			wantScenario: "urgent",
			wantAudio:    &toastXMLAudio{Loop: "true"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildToastXML(tc.msg, tc.iconSrc)
			doc := decodeToastXML(t, raw)

			if doc.Duration != tc.wantDuration {
				t.Errorf("duration = %q, want %q\n%s", doc.Duration, tc.wantDuration, raw)
			}
			if doc.Scenario != tc.wantScenario {
				t.Errorf("scenario = %q, want %q\n%s", doc.Scenario, tc.wantScenario, raw)
			}
			binding := doc.Visual.Binding
			if binding.Template != "ToastGeneric" {
				t.Errorf("binding template = %q, want ToastGeneric\n%s", binding.Template, raw)
			}
			if len(binding.Texts) != 2 || binding.Texts[0] != tc.msg.Title || binding.Texts[1] != tc.msg.Body {
				t.Errorf("text 元素 = %q, want [%q %q]\n%s", binding.Texts, tc.msg.Title, tc.msg.Body, raw)
			}
			switch {
			case tc.wantImage == nil && binding.Image != nil:
				t.Errorf("不应输出图片元素:\n%s", raw)
			case tc.wantImage != nil && (binding.Image == nil || *binding.Image != *tc.wantImage):
				t.Errorf("image = %+v, want %+v\n%s", binding.Image, tc.wantImage, raw)
			}
			switch {
			case tc.wantAudio == nil && doc.Audio != nil:
				t.Errorf("不应输出 audio 元素:\n%s", raw)
			case tc.wantAudio != nil && (doc.Audio == nil || *doc.Audio != *tc.wantAudio):
				t.Errorf("audio = %+v, want %+v\n%s", doc.Audio, tc.wantAudio, raw)
			}

			// 元素位置约束：image 在 binding 内；audio 在 visual 之后、根元素闭合之前
			if binding.Image != nil {
				if i := strings.Index(raw, "<image"); !(i > strings.LastIndex(raw, "</text>") && i < strings.Index(raw, "</binding>")) {
					t.Errorf("image 元素不在 binding 内:\n%s", raw)
				}
			}
			if doc.Audio != nil {
				if i := strings.Index(raw, "<audio"); !(i > strings.Index(raw, "</visual>") && i < strings.LastIndex(raw, "</toast>")) {
					t.Errorf("audio 元素不在 visual 之后:\n%s", raw)
				}
			}
		})
	}

	// JSON 文本可能携带控制字符，不得破坏 XML 结构
	t.Run("控制字符保持 XML 合法", func(t *testing.T) {
		decodeToastXML(t, buildToastXML(ipc.NotifyMsg{Title: "x\x00y\x01z", Body: "\r\n"}, ""))
	})
}

func TestToastImageSource(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"盘符绝对路径", `C:\icons\sender.png`, "file:///C:/icons/sender.png"},
		{"正斜杠路径", "C:/icons/sender.png", "file:///C:/icons/sender.png"},
		{"空格", `C:\icons\a b.png`, "file:///C:/icons/a%20b.png"},
		{"百分号", `C:\icons\100%.png`, "file:///C:/icons/100%25.png"},
		{"井号", `C:\icons\a#b.png`, "file:///C:/icons/a%23b.png"},
		{"问号", `C:\icons\a?b.png`, "file:///C:/icons/a%3Fb.png"},
		{"路径允许的保留字符不转义", `C:\icons\a+b&c=d.png`, "file:///C:/icons/a+b&c=d.png"},
		{"UNC 路径", `\\server\share\icon.png`, "file://server/share/icon.png"},
		{"UNC 带空格与井号", `\\server\share\a b#1.png`, "file://server/share/a%20b%231.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toastImageSource(tc.path); got != tc.want {
				t.Errorf("toastImageSource(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}

	t.Run("非 ASCII 路径按 UTF-8 百分号编码", func(t *testing.T) {
		cases := []struct {
			name     string
			path     string
			wantHost string
			wantPath string
		}{
			{"盘符路径", `C:\icons\通知 图标.png`, "", "/C:/icons/通知 图标.png"},
			{"UNC 路径", `\\server\share\通知.png`, "server", "/share/通知.png"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				raw := toastImageSource(tc.path)
				for _, r := range raw {
					if r > unicode.MaxASCII {
						t.Fatalf("toastImageSource(%q) = %q 含非 ASCII 字符", tc.path, raw)
					}
				}
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatalf("toastImageSource(%q) = %q 不是合法 URI: %v", tc.path, raw, err)
				}
				if u.Scheme != "file" || u.Host != tc.wantHost || u.Path != tc.wantPath {
					t.Errorf("toastImageSource(%q) 解析为 scheme=%q host=%q path=%q, want file %q %q",
						tc.path, u.Scheme, u.Host, u.Path, tc.wantHost, tc.wantPath)
				}
			})
		}
	})

	t.Run("相对路径解析为绝对 file URI", func(t *testing.T) {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatalf("os.Getwd: %v", err)
		}
		rel := filepath.Join("icons", "a b.png")
		got, want := toastImageSource(rel), toastImageSource(filepath.Join(wd, rel))
		if got != want || !strings.HasPrefix(got, "file:///") {
			t.Errorf("toastImageSource(%q) = %q, want absolute file URI %q", rel, got, want)
		}
	})
}

func TestWindowsToastNotifier_SetAppName(t *testing.T) {
	var gotGroup string
	toast := &WindowsToastNotifier{
		aumid:    "com.example.App",
		fallback: &toastSpyNotifier{},
		show: func(_, _, _, group string, _ *time.Time) error {
			gotGroup = group
			return nil
		},
	}
	if err := toast.Show(ipc.NotifyMsg{ID: "1", Title: "t"}); err != nil {
		t.Fatalf("Show default: %v", err)
	}
	if gotGroup != DefaultAppName {
		t.Fatalf("default group = %q, want %q", gotGroup, DefaultAppName)
	}

	toast.SetAppName("  BLE Notification Sync  ")
	if err := toast.Show(ipc.NotifyMsg{ID: "2", Title: "t"}); err != nil {
		t.Fatalf("Show custom: %v", err)
	}
	if gotGroup != "BLE Notification Sync" {
		t.Fatalf("custom group = %q, want %q", gotGroup, "BLE Notification Sync")
	}

	longName := strings.Repeat("AppName-", 12)
	toast.SetAppName(longName)
	if err := toast.Show(ipc.NotifyMsg{ID: "3", Title: "t"}); err != nil {
		t.Fatalf("Show long: %v", err)
	}
	if units := len(utf16.Encode([]rune(gotGroup))); units > toastTagMaxUTF16 {
		t.Fatalf("normalized group length = %d UTF-16 units, want <= %d", units, toastTagMaxUTF16)
	}

	toast.SetAppName("   ")
	if err := toast.Show(ipc.NotifyMsg{ID: "4", Title: "t"}); err != nil {
		t.Fatalf("Show blank: %v", err)
	}
	if gotGroup != DefaultAppName {
		t.Fatalf("blank group should fall back to %q, got %q", DefaultAppName, gotGroup)
	}
}
