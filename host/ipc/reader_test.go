package ipc_test

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"simple-tray-host/ipc"
)

// errorReader produces a predefined error on Read.
type errorReader struct {
	err error
}

func (er *errorReader) Read(p []byte) (n int, err error) {
	return 0, er.err
}

func TestReader_NormalRouting_NotifyAndShutdown(t *testing.T) {
	input := `{"type":"notify","id":"n1","title":"Task Done","body":"All tests passed","urgency":"normal","timeout":5000}` + "\n" +
		`{"type":"shutdown"}` + "\n"

	var receivedNotify ipc.NotifyMsg
	var notifyCalled bool
	var shutdownCalled bool
	var eofCalled bool
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		nil,
		func(msg ipc.NotifyMsg) {
			notifyCalled = true
			receivedNotify = msg
		},
		func() {
			shutdownCalled = true
		},
		func(err ipc.ErrorMsg) {
			errorsReceived = append(errorsReceived, err)
		},
		func() {
			eofCalled = true
		},
	)

	err := r.Listen()
	if err != nil {
		t.Fatalf("Listen returned unexpected error: %v", err)
	}

	if !notifyCalled {
		t.Errorf("expected onNotify to be called")
	}
	if receivedNotify.ID != "n1" || receivedNotify.Title != "Task Done" || receivedNotify.Body != "All tests passed" {
		t.Errorf("unexpected NotifyMsg: %+v", receivedNotify)
	}
	if receivedNotify.Timeout == nil || *receivedNotify.Timeout != 5000 {
		t.Errorf("expected Timeout 5000, got %v", receivedNotify.Timeout)
	}

	if !shutdownCalled {
		t.Errorf("expected onShutdown to be called")
	}
	if !eofCalled {
		t.Errorf("expected onEOF to be called")
	}
	if len(errorsReceived) != 0 {
		t.Errorf("expected 0 errors, got: %+v", errorsReceived)
	}
}

func TestReader_NormalRouting_Update(t *testing.T) {
	input := `{"type":"update","id":"menu-1","text":"New Text","checked":true,"disabled":false}` + "\n" +
		`{"type":"update","id":"menu-2","checked":false}` + "\n" +
		`{"type":"update","id":"menu-3","text":"Reload"}` + "\n" +
		`{"type":"update","id":"menu-4","disabled":true}` + "\n"

	var receivedUpdates []ipc.UpdateMsg
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		func(msg ipc.UpdateMsg) {
			receivedUpdates = append(receivedUpdates, msg)
		},
		nil,
		nil,
		func(err ipc.ErrorMsg) {
			errorsReceived = append(errorsReceived, err)
		},
	)

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if len(errorsReceived) != 0 {
		t.Fatalf("expected 0 errors, got: %+v", errorsReceived)
	}
	if len(receivedUpdates) != 4 {
		t.Fatalf("expected 4 updates, got %d", len(receivedUpdates))
	}

	// Update 1: full fields
	u1 := receivedUpdates[0]
	if u1.ID != "menu-1" || u1.Text == nil || *u1.Text != "New Text" || u1.Checked == nil || *u1.Checked != true || u1.Disabled == nil || *u1.Disabled != false {
		t.Errorf("unexpected u1: %+v", u1)
	}

	// Update 2: checked only
	u2 := receivedUpdates[1]
	if u2.ID != "menu-2" || u2.Text != nil || u2.Checked == nil || *u2.Checked != false || u2.Disabled != nil {
		t.Errorf("unexpected u2: %+v", u2)
	}

	// Update 3: text only
	u3 := receivedUpdates[2]
	if u3.ID != "menu-3" || u3.Text == nil || *u3.Text != "Reload" || u3.Checked != nil || u3.Disabled != nil {
		t.Errorf("unexpected u3: %+v", u3)
	}

	// Update 4: disabled only
	u4 := receivedUpdates[3]
	if u4.ID != "menu-4" || u4.Text != nil || u4.Checked != nil || u4.Disabled == nil || *u4.Disabled != true {
		t.Errorf("unexpected u4: %+v", u4)
	}
}

func TestReader_Update_IDValidation(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "missing id field",
			line: `{"type":"update","text":"Updated"}` + "\n",
		},
		{
			name: "empty id field",
			line: `{"type":"update","id":"","text":"Updated"}` + "\n",
		},
		{
			name: "whitespace id field",
			line: `{"type":"update","id":"   \t  ","text":"Updated"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var updateCalled bool
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				func(msg ipc.UpdateMsg) { updateCalled = true },
				nil,
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if updateCalled {
				t.Errorf("onUpdate should not be called when ID is empty or missing")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
			if !strings.Contains(errorsReceived[0].Message, "update message id is required") {
				t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
			}
		})
	}
}

func TestReader_Notify_IDValidation(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "missing id field",
			line: `{"type":"notify","title":"Title","body":"Body"}` + "\n",
		},
		{
			name: "empty id field",
			line: `{"type":"notify","id":"","title":"Title","body":"Body"}` + "\n",
		},
		{
			name: "whitespace id field",
			line: `{"type":"notify","id":"  \t ","title":"Title","body":"Body"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var notifyCalled bool
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				func(msg ipc.NotifyMsg) { notifyCalled = true },
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if notifyCalled {
				t.Errorf("onNotify should not be called when ID is empty or missing")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
			if !strings.Contains(errorsReceived[0].Message, "notify message missing id") {
				t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
			}
		})
	}
}

func TestReader_Notify_RequiredFieldsValidation(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "missing title field",
			line: `{"type":"notify","id":"n1","body":"Only Body"}` + "\n",
		},
		{
			name: "empty title field",
			line: `{"type":"notify","id":"n1","title":"","body":"Body"}` + "\n",
		},
		{
			name: "whitespace title field",
			line: `{"type":"notify","id":"n1","title":"   \t  \n ","body":"Body"}` + "\n",
		},
		{
			name: "missing body field",
			line: `{"type":"notify","id":"n1","title":"Only Title"}` + "\n",
		},
		{
			name: "empty body field",
			line: `{"type":"notify","id":"n1","title":"Title","body":""}` + "\n",
		},
		{
			name: "whitespace body field",
			line: `{"type":"notify","id":"n1","title":"Title","body":" \t \r\n "}` + "\n",
		},
		{
			name: "both title and body empty",
			line: `{"type":"notify","id":"n1","title":"","body":""}` + "\n",
		},
		{
			name: "both title and body missing",
			line: `{"type":"notify","id":"n1"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var notifyCalled bool
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				func(msg ipc.NotifyMsg) { notifyCalled = true },
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if notifyCalled {
				t.Errorf("onNotify should not be called when title or body is invalid")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
			if !strings.Contains(errorsReceived[0].Message, "notify requires non-empty title and body") {
				t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
			}
			if errorsReceived[0].Fatal {
				t.Errorf("expected non-fatal error")
			}
		})
	}

	t.Run("recovery and self-healing after invalid notify", func(t *testing.T) {
		input := `{"type":"notify","id":"bad-1","title":"","body":"Body"}` + "\n" +
			`{"type":"notify","id":"good-1","title":"Valid Title","body":"Valid Body"}` + "\n" +
			`{"type":"shutdown"}` + "\n"

		var receivedNotifies []ipc.NotifyMsg
		var shutdownCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			func(msg ipc.NotifyMsg) { receivedNotifies = append(receivedNotifies, msg) },
			func() { shutdownCalled = true },
			func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if len(errorsReceived) != 1 {
			t.Fatalf("expected 1 error, got %d", len(errorsReceived))
		}
		if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
			t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
		}
		if len(receivedNotifies) != 1 {
			t.Fatalf("expected 1 valid notify delivered, got %d", len(receivedNotifies))
		}
		if receivedNotifies[0].ID != "good-1" || receivedNotifies[0].Title != "Valid Title" || receivedNotifies[0].Body != "Valid Body" {
			t.Errorf("unexpected notify delivered: %+v", receivedNotifies[0])
		}
		if !shutdownCalled {
			t.Errorf("expected shutdown to be called")
		}
	})
}

func TestReader_Notify_TimeoutValidation(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		expectError bool
		errSnippet  string
		expectMsg   bool
		expectedTO  *int
	}{
		{
			name:        "negative timeout -1",
			line:        `{"type":"notify","id":"n-neg1","title":"Title","body":"Body","timeout":-1}` + "\n",
			expectError: true,
			errSnippet:  "notify timeout cannot be negative",
			expectMsg:   false,
		},
		{
			name:        "negative timeout -5000",
			line:        `{"type":"notify","id":"n-neg5000","title":"Title","body":"Body","timeout":-5000}` + "\n",
			expectError: true,
			errSnippet:  "notify timeout cannot be negative",
			expectMsg:   false,
		},
		{
			name:        "zero timeout allowed",
			line:        `{"type":"notify","id":"n-zero","title":"Title","body":"Body","timeout":0}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedTO:  ipc.IntPtr(0),
		},
		{
			name:        "positive timeout allowed",
			line:        `{"type":"notify","id":"n-pos","title":"Title","body":"Body","timeout":3000}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedTO:  ipc.IntPtr(3000),
		},
		{
			name:        "timeout above int32 max rejected",
			line:        `{"type":"notify","id":"n-over","title":"Title","body":"Body","timeout":2147483648}` + "\n",
			expectError: true,
			errSnippet:  "notify timeout exceeds maximum",
			expectMsg:   false,
		},
		{
			name:        "timeout exactly int32 max allowed",
			line:        `{"type":"notify","id":"n-maxok","title":"Title","body":"Body","timeout":2147483647}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedTO:  ipc.IntPtr(2147483647),
		},
		{
			name:        "omitted timeout allowed",
			line:        `{"type":"notify","id":"n-omit","title":"Title","body":"Body"}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedTO:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var receivedMsg *ipc.NotifyMsg
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				func(msg ipc.NotifyMsg) { receivedMsg = &msg },
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if tc.expectError {
				if receivedMsg != nil {
					t.Errorf("onNotify should not be called for negative timeout")
				}
				if len(errorsReceived) != 1 {
					t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
				}
				if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
					t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
				}
				if !strings.Contains(errorsReceived[0].Message, tc.errSnippet) {
					t.Errorf("expected error containing %q, got %q", tc.errSnippet, errorsReceived[0].Message)
				}
				if errorsReceived[0].Fatal {
					t.Errorf("expected non-fatal error")
				}
			} else {
				if len(errorsReceived) != 0 {
					t.Errorf("expected 0 errors, got %+v", errorsReceived)
				}
				if receivedMsg == nil {
					t.Fatalf("expected onNotify to be called, got nil")
				}
				if tc.expectedTO == nil {
					if receivedMsg.Timeout != nil {
						t.Errorf("expected nil Timeout, got %v", *receivedMsg.Timeout)
					}
				} else {
					if receivedMsg.Timeout == nil || *receivedMsg.Timeout != *tc.expectedTO {
						t.Errorf("expected Timeout %v, got %v", *tc.expectedTO, receivedMsg.Timeout)
					}
				}
			}
		})
	}

	t.Run("recovery and self-healing after negative timeout", func(t *testing.T) {
		input := `{"type":"notify","id":"bad-to","title":"Title","body":"Body","timeout":-10}` + "\n" +
			`{"type":"notify","id":"good-to","title":"Title","body":"Body","timeout":5000}` + "\n" +
			`{"type":"shutdown"}` + "\n"

		var receivedNotifies []ipc.NotifyMsg
		var shutdownCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			func(msg ipc.NotifyMsg) { receivedNotifies = append(receivedNotifies, msg) },
			func() { shutdownCalled = true },
			func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if len(errorsReceived) != 1 {
			t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
		}
		if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
			t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
		}
		if len(receivedNotifies) != 1 {
			t.Fatalf("expected 1 valid notify delivered, got %d", len(receivedNotifies))
		}
		if receivedNotifies[0].ID != "good-to" || receivedNotifies[0].Timeout == nil || *receivedNotifies[0].Timeout != 5000 {
			t.Errorf("unexpected notify delivered: %+v", receivedNotifies[0])
		}
		if !shutdownCalled {
			t.Errorf("expected shutdown to be called")
		}
	})
}

func TestReader_Notify_ExpireAfterValidation(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		expectError bool
		errSnippet  string
		expectMsg   bool
		expectedEA  *int
	}{
		{
			name:        "negative expireAfter -1",
			line:        `{"type":"notify","id":"ea-neg1","title":"Title","body":"Body","expireAfter":-1}` + "\n",
			expectError: true,
			errSnippet:  "notify expireAfter cannot be negative",
			expectMsg:   false,
		},
		{
			name:        "negative expireAfter -5000",
			line:        `{"type":"notify","id":"ea-neg5000","title":"Title","body":"Body","expireAfter":-5000}` + "\n",
			expectError: true,
			errSnippet:  "notify expireAfter cannot be negative",
			expectMsg:   false,
		},
		{
			name:        "zero expireAfter allowed",
			line:        `{"type":"notify","id":"ea-zero","title":"Title","body":"Body","expireAfter":0}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedEA:  ipc.IntPtr(0),
		},
		{
			name:        "positive expireAfter allowed",
			line:        `{"type":"notify","id":"ea-pos","title":"Title","body":"Body","expireAfter":60000}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedEA:  ipc.IntPtr(60000),
		},
		{
			name:        "expireAfter above int32 max rejected",
			line:        `{"type":"notify","id":"ea-over","title":"Title","body":"Body","expireAfter":2147483648}` + "\n",
			expectError: true,
			errSnippet:  "notify expireAfter exceeds maximum",
			expectMsg:   false,
		},
		{
			name:        "expireAfter exactly int32 max allowed",
			line:        `{"type":"notify","id":"ea-maxok","title":"Title","body":"Body","expireAfter":2147483647}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedEA:  ipc.IntPtr(2147483647),
		},
		{
			name:        "omitted expireAfter allowed",
			line:        `{"type":"notify","id":"ea-omit","title":"Title","body":"Body"}` + "\n",
			expectError: false,
			expectMsg:   true,
			expectedEA:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var receivedMsg *ipc.NotifyMsg
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				func(msg ipc.NotifyMsg) { receivedMsg = &msg },
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if tc.expectError {
				if receivedMsg != nil {
					t.Errorf("onNotify should not be called for invalid expireAfter")
				}
				if len(errorsReceived) != 1 {
					t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
				}
				if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
					t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
				}
				if !strings.Contains(errorsReceived[0].Message, tc.errSnippet) {
					t.Errorf("expected error containing %q, got %q", tc.errSnippet, errorsReceived[0].Message)
				}
				if errorsReceived[0].Fatal {
					t.Errorf("expected non-fatal error")
				}
			} else {
				if len(errorsReceived) != 0 {
					t.Errorf("expected 0 errors, got %+v", errorsReceived)
				}
				if receivedMsg == nil {
					t.Fatalf("expected onNotify to be called, got nil")
				}
				if tc.expectedEA == nil {
					if receivedMsg.ExpireAfter != nil {
						t.Errorf("expected nil ExpireAfter, got %v", *receivedMsg.ExpireAfter)
					}
				} else {
					if receivedMsg.ExpireAfter == nil || *receivedMsg.ExpireAfter != *tc.expectedEA {
						t.Errorf("expected ExpireAfter %v, got %v", *tc.expectedEA, receivedMsg.ExpireAfter)
					}
				}
			}
		})
	}

	t.Run("recovery and self-healing after invalid expireAfter", func(t *testing.T) {
		input := `{"type":"notify","id":"bad-ea","title":"Title","body":"Body","expireAfter":-10}` + "\n" +
			`{"type":"notify","id":"good-ea","title":"Title","body":"Body","expireAfter":5000}` + "\n" +
			`{"type":"shutdown"}` + "\n"

		var receivedNotifies []ipc.NotifyMsg
		var shutdownCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			func(msg ipc.NotifyMsg) { receivedNotifies = append(receivedNotifies, msg) },
			func() { shutdownCalled = true },
			func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if len(errorsReceived) != 1 {
			t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
		}
		if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
			t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
		}
		if len(receivedNotifies) != 1 {
			t.Fatalf("expected 1 valid notify delivered, got %d", len(receivedNotifies))
		}
		if receivedNotifies[0].ID != "good-ea" || receivedNotifies[0].ExpireAfter == nil || *receivedNotifies[0].ExpireAfter != 5000 {
			t.Errorf("unexpected notify delivered: %+v", receivedNotifies[0])
		}
		if !shutdownCalled {
			t.Errorf("expected shutdown to be called")
		}
	})
}

func TestReader_InvalidUpdatePayload(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "invalid checked type",
			line: `{"type":"update","id":"m1","checked":"not-a-bool"}` + "\n",
		},
		{
			name: "invalid disabled type",
			line: `{"type":"update","id":"m2","disabled":"not-a-bool"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var errorsReceived []ipc.ErrorMsg
			var updateCalled bool

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				func(msg ipc.UpdateMsg) { updateCalled = true },
				nil,
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if updateCalled {
				t.Errorf("onUpdate should not be called on invalid payload")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d", len(errorsReceived))
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
		})
	}
}

func TestReader_CRLF_And_Whitespace(t *testing.T) {
	input := "\r\n" +
		"   \t  \r\n" +
		"{\"type\":\"notify\",\"id\":\"n2\",\"title\":\"CRLF Test\",\"body\":\"Windows newline\"}\r\n" +
		"\n" +
		"{\"type\":\"update\",\"id\":\"u2\",\"text\":\"CRLF Update\"}\r\n" +
		"\n" +
		"{\"type\":\"shutdown\"}\r\n"

	var notifyCount int
	var updateCount int
	var shutdownCount int
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		func(msg ipc.UpdateMsg) {
			updateCount++
		},
		func(msg ipc.NotifyMsg) {
			notifyCount++
		},
		func() {
			shutdownCount++
		},
		func(err ipc.ErrorMsg) {
			errorsReceived = append(errorsReceived, err)
		},
	)

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if notifyCount != 1 {
		t.Errorf("expected 1 notify, got %d", notifyCount)
	}
	if updateCount != 1 {
		t.Errorf("expected 1 update, got %d", updateCount)
	}
	if shutdownCount != 1 {
		t.Errorf("expected 1 shutdown, got %d", shutdownCount)
	}
	if len(errorsReceived) != 0 {
		t.Errorf("expected no errors for blank lines/CRLF, got: %+v", errorsReceived)
	}
}

func TestReader_InvalidJSON(t *testing.T) {
	input := `{"type": broken json` + "\n" +
		`{"type":"shutdown"}` + "\n"

	var shutdownCalled bool
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		nil,
		nil,
		func() { shutdownCalled = true },
		func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
	)

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if len(errorsReceived) != 1 {
		t.Fatalf("expected 1 error, got %d", len(errorsReceived))
	}
	if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
		t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
	}
	if errorsReceived[0].Fatal {
		t.Errorf("expected non-fatal error")
	}
	if !shutdownCalled {
		t.Errorf("expected subsequent shutdown message to be processed")
	}
}

func TestReader_InvalidNotifyPayload(t *testing.T) {
	// Timeout should be an int, not a string
	input := `{"type":"notify","id":"n3","title":"T","body":"B","timeout":"invalid_number"}` + "\n"

	var errorsReceived []ipc.ErrorMsg
	var notifyCalled bool

	r := ipc.NewReader(
		strings.NewReader(input),
		nil,
		func(msg ipc.NotifyMsg) { notifyCalled = true },
		nil,
		func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
	)

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if notifyCalled {
		t.Errorf("onNotify should not be called on invalid notify payload")
	}
	if len(errorsReceived) != 1 {
		t.Fatalf("expected 1 error, got %d", len(errorsReceived))
	}
	if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
		t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
	}
}

func TestReader_UnknownMessageType(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "arbitrary type",
			line: `{"type":"ping"}` + "\n",
		},
		{
			name: "outbound type received on stdin",
			line: `{"type":"click","id":"foo"}` + "\n",
		},
		{
			name: "missing type field",
			line: `{"id":"no-type"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var errorsReceived []ipc.ErrorMsg
			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				nil,
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d", len(errorsReceived))
			}
			if errorsReceived[0].Code != ipc.ErrCodeUnknownType {
				t.Errorf("expected ErrCodeUnknownType, got %s", errorsReceived[0].Code)
			}
			if errorsReceived[0].Fatal {
				t.Errorf("expected non-fatal error")
			}
		})
	}
}

func TestReader_MaxLineLength_64KB_SelfHealing(t *testing.T) {
	t.Run("line exactly 64KB is allowed", func(t *testing.T) {
		prefix := `{"type":"notify","id":"exact64k","title":"T","body":"`
		suffix := `"}` + "\n"
		padLen := ipc.MaxLineLength - len(prefix) - (len(suffix) - 1) // exclude \n from line length
		exactLine := prefix + strings.Repeat("A", padLen) + suffix

		if len(exactLine)-1 != ipc.MaxLineLength {
			t.Fatalf("precondition failed: exactLine len=%d, expected=%d", len(exactLine)-1, ipc.MaxLineLength)
		}

		var notifyCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(exactLine),
			nil,
			func(msg ipc.NotifyMsg) {
				notifyCalled = true
				if msg.ID != "exact64k" {
					t.Errorf("unexpected ID: %s", msg.ID)
				}
			},
			nil,
			func(err ipc.ErrorMsg) {
				errorsReceived = append(errorsReceived, err)
			},
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if !notifyCalled {
			t.Errorf("expected 64KB message to be processed")
		}
		if len(errorsReceived) != 0 {
			t.Errorf("expected no errors, got: %+v", errorsReceived)
		}
	})

	t.Run("line exceeding 64KB is discarded and recovers next line", func(t *testing.T) {
		// Create a line of ~80KB followed by a valid shutdown line
		oversizedLine := `{"type":"notify","id":"huge","title":"T","body":"` + strings.Repeat("X", 80*1024) + `"}` + "\n"
		validShutdown := `{"type":"shutdown"}` + "\n"

		input := oversizedLine + validShutdown

		var shutdownCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			nil,
			func() { shutdownCalled = true },
			func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if len(errorsReceived) != 1 {
			t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
		}
		if errorsReceived[0].Code != ipc.ErrCodeMessageTooLarge {
			t.Errorf("expected MESSAGE_TOO_LARGE, got %s", errorsReceived[0].Code)
		}
		if errorsReceived[0].Fatal {
			t.Errorf("expected non-fatal error")
		}
		if !shutdownCalled {
			t.Errorf("expected next valid message to be processed after oversized line discard")
		}
	})

	t.Run("multi-chunk 128KB line drained cleanly", func(t *testing.T) {
		hugeLine := strings.Repeat("B", 128*1024) + "\n"
		validShutdown := `{"type":"shutdown"}` + "\n"
		input := hugeLine + validShutdown

		var shutdownCalled bool
		var errorsReceived []ipc.ErrorMsg

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			nil,
			func() { shutdownCalled = true },
			func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if len(errorsReceived) != 1 {
			t.Fatalf("expected exactly 1 MESSAGE_TOO_LARGE error, got %d", len(errorsReceived))
		}
		if errorsReceived[0].Code != ipc.ErrCodeMessageTooLarge {
			t.Errorf("expected MESSAGE_TOO_LARGE, got %s", errorsReceived[0].Code)
		}
		if !shutdownCalled {
			t.Errorf("expected shutdown to be called")
		}
	})
}

func TestReader_EOF_Handling(t *testing.T) {
	t.Run("EOF without trailing newline processes last line", func(t *testing.T) {
		input := `{"type":"shutdown"}` // no trailing newline

		var shutdownCalled bool
		var eofCalled bool

		r := ipc.NewReader(
			strings.NewReader(input),
			nil,
			nil,
			func() { shutdownCalled = true },
			nil,
		)
		r.SetOnEOF(func() { eofCalled = true })

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}

		if !shutdownCalled {
			t.Errorf("expected last line without newline to be processed")
		}
		if !eofCalled {
			t.Errorf("expected onEOF to be called")
		}
	})

	t.Run("immediate EOF on empty stream", func(t *testing.T) {
		var eofCalled bool
		r := ipc.NewReader(
			strings.NewReader(""),
			nil,
			nil,
			nil,
			nil,
			func() { eofCalled = true },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("Listen failed: %v", err)
		}
		if !eofCalled {
			t.Errorf("expected onEOF to be called on empty stream")
		}
	})
}

func TestReader_PipeErrors(t *testing.T) {
	t.Run("closed pipe triggers onEOF and returns nil", func(t *testing.T) {
		var eofCalled bool
		r := ipc.NewReader(
			&errorReader{err: io.ErrClosedPipe},
			nil,
			nil,
			nil,
			nil,
			func() { eofCalled = true },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("expected nil on ErrClosedPipe, got %v", err)
		}
		if !eofCalled {
			t.Errorf("expected onEOF to be called")
		}
	})

	t.Run("broken pipe string error triggers onEOF and returns nil", func(t *testing.T) {
		var eofCalled bool
		r := ipc.NewReader(
			&errorReader{err: errors.New("read: broken pipe")},
			nil,
			nil,
			nil,
			nil,
			func() { eofCalled = true },
		)

		if err := r.Listen(); err != nil {
			t.Fatalf("expected nil on broken pipe, got %v", err)
		}
		if !eofCalled {
			t.Errorf("expected onEOF to be called")
		}
	})

	t.Run("unexpected error is returned by Listen", func(t *testing.T) {
		customErr := errors.New("hardware device disconnected")
		r := ipc.NewReader(
			&errorReader{err: customErr},
			nil,
			nil,
			nil,
			nil,
		)

		err := r.Listen()
		if err == nil {
			t.Fatalf("expected error returned, got nil")
		}
		if !errors.Is(err, customErr) {
			t.Errorf("expected %v, got %v", customErr, err)
		}
	})
}

func TestReader_SetLocale_IDValidation(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "missing id field",
			line: `{"type":"setLocale","locale":"zh-CN"}` + "\n",
		},
		{
			name: "empty id field",
			line: `{"type":"setLocale","id":"","locale":"zh-CN"}` + "\n",
		},
		{
			name: "whitespace id field",
			line: `{"type":"setLocale","id":"  \t ","locale":"zh-CN"}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var setLocaleCalled bool
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				nil,
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)
			r.SetOnSetLocale(func(msg ipc.SetLocaleMsg) { setLocaleCalled = true })

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if setLocaleCalled {
				t.Errorf("onSetLocale should not be called when ID is empty or missing")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
			if !strings.Contains(errorsReceived[0].Message, "setLocale message id is required") {
				t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
			}
			if errorsReceived[0].Fatal {
				t.Errorf("expected non-fatal error")
			}
		})
	}
}

func TestReader_SetLocale_LocaleValidation(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{
			name: "missing locale field",
			line: `{"type":"setLocale","id":"sl-1"}` + "\n",
		},
		{
			name: "empty locale field",
			line: `{"type":"setLocale","id":"sl-1","locale":""}` + "\n",
		},
		{
			name: "whitespace locale field",
			line: `{"type":"setLocale","id":"sl-1","locale":"   \t "}` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var setLocaleCalled bool
			var errorsReceived []ipc.ErrorMsg

			r := ipc.NewReader(
				strings.NewReader(tc.line),
				nil,
				nil,
				nil,
				func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
			)
			r.SetOnSetLocale(func(msg ipc.SetLocaleMsg) { setLocaleCalled = true })

			if err := r.Listen(); err != nil {
				t.Fatalf("Listen returned error: %v", err)
			}

			if setLocaleCalled {
				t.Errorf("onSetLocale should not be called when locale is empty or missing")
			}
			if len(errorsReceived) != 1 {
				t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
			}
			if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
				t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
			}
			if !strings.Contains(errorsReceived[0].Message, "setLocale message locale is required") {
				t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
			}
			if errorsReceived[0].Fatal {
				t.Errorf("expected non-fatal error")
			}
		})
	}
}

func TestReader_SetLocale_InvalidPayload(t *testing.T) {
	// locale 字段类型错误（字符串字段收到对象）等 payload 级非法 JSON
	input := `{"type":"setLocale","id":"sl-1","locale":{"raw":"not-a-string"}}` + "\n" +
		`{"type":"setLocale","id":"sl-2","locale":"zh-CN"}` + "\n" +
		`{"type":"shutdown"}` + "\n"

	var received []ipc.SetLocaleMsg
	var shutdownCalled bool
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		nil,
		nil,
		func() { shutdownCalled = true },
		func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
	)
	r.SetOnSetLocale(func(msg ipc.SetLocaleMsg) { received = append(received, msg) })

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if len(errorsReceived) != 1 {
		t.Fatalf("expected 1 error, got %d: %+v", len(errorsReceived), errorsReceived)
	}
	if errorsReceived[0].Code != ipc.ErrCodeInvalidJSON {
		t.Errorf("expected ErrCodeInvalidJSON, got %s", errorsReceived[0].Code)
	}
	if !strings.Contains(errorsReceived[0].Message, "invalid setLocale message") {
		t.Errorf("unexpected error message: %s", errorsReceived[0].Message)
	}
	if len(received) != 1 || received[0].ID != "sl-2" || received[0].Locale != "zh-CN" {
		t.Errorf("expected valid setLocale after invalid payload to be dispatched, got %+v", received)
	}
	if !shutdownCalled {
		t.Errorf("expected subsequent shutdown to be processed")
	}
}

func TestReader_SetLocale_NormalDispatch(t *testing.T) {
	input := `{"type":"setLocale","id":"sl-ok-1","locale":"zh-CN"}` + "\n" +
		`{"type":"setLocale","id":"sl-ok-2","locale":"en_US.UTF-8"}` + "\n" +
		`{"type":"shutdown"}` + "\n"

	var received []ipc.SetLocaleMsg
	var shutdownCalled bool
	var errorsReceived []ipc.ErrorMsg

	r := ipc.NewReader(
		strings.NewReader(input),
		nil,
		nil,
		func() { shutdownCalled = true },
		func(err ipc.ErrorMsg) { errorsReceived = append(errorsReceived, err) },
	)
	r.SetOnSetLocale(func(msg ipc.SetLocaleMsg) { received = append(received, msg) })

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}

	if len(errorsReceived) != 0 {
		t.Errorf("expected 0 errors, got: %+v", errorsReceived)
	}
	if len(received) != 2 {
		t.Fatalf("expected 2 setLocale messages, got %d", len(received))
	}
	if received[0].Type != ipc.TypeSetLocale || received[0].ID != "sl-ok-1" || received[0].Locale != "zh-CN" {
		t.Errorf("unexpected first SetLocaleMsg: %+v", received[0])
	}
	if received[1].ID != "sl-ok-2" || received[1].Locale != "en_US.UTF-8" {
		t.Errorf("unexpected second SetLocaleMsg: %+v", received[1])
	}
	if !shutdownCalled {
		t.Errorf("expected shutdown to be called")
	}
}

func TestReader_SetLocale_UnderscoreSeparatorPassedThrough(t *testing.T) {
	// reader 层不做标签归一化（zh_CN 原样透传），归一化是宿主 main/i18n 层职责
	input := `{"type":"setLocale","id":"sl-sep","locale":"zh_CN.UTF-8"}`
	var received *ipc.SetLocaleMsg

	r := ipc.NewReader(strings.NewReader(input), nil, nil, nil, nil)
	r.SetOnSetLocale(func(msg ipc.SetLocaleMsg) { received = &msg })

	if err := r.Listen(); err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}
	if received == nil {
		t.Fatalf("expected onSetLocale to be called")
	}
	if received.Locale != "zh_CN.UTF-8" {
		t.Errorf("reader must pass locale through unnormalized, got %q", received.Locale)
	}
}

func TestReader_NilCallbacks(t *testing.T) {
	// Reader should not panic on any incoming message or error when callbacks are nil
	inputs := []string{
		`{"type":"notify","id":"1","title":"t","body":"b"}` + "\n",
		`{"type":"update","id":"u1","text":"New Text"}` + "\n",
		`{"type":"setLocale","id":"sl-1","locale":"zh-CN"}` + "\n",
		`{"type":"shutdown"}` + "\n",
		`{bad json` + "\n",
		`{"type":"unknown"}` + "\n",
		strings.Repeat("X", 70*1024) + "\n",
		"",
	}

	for i, inp := range inputs {
		t.Run(fmt.Sprintf("case_%d", i), func(t *testing.T) {
			r := ipc.NewReader(strings.NewReader(inp), nil, nil, nil, nil)
			if err := r.Listen(); err != nil {
				t.Fatalf("Listen failed: %v", err)
			}
		})
	}
}
