package state

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "hello world", want: "hello world"},
		{name: "csi colors", in: "\x1b[31m--- FAIL:\x1b[0m TestFoo", want: "--- FAIL: TestFoo"},
		{name: "tput sgr0 nF sequence", in: "\x1b(B\x1b[m--- FAIL: TestX", want: "--- FAIL: TestX"},
		{name: "osc8 link", in: "\x1b]8;;https://example.com\x07WARN\x1b]8;;\x07: slow", want: "WARN: slow"},
		{name: "osc ST", in: "\x1b]0;title\x1b\\ready", want: "ready"},
		{name: "dcs sixel", in: "pre\x1bP0;1;q#0\x1b\\post", want: "prepost"},
		{name: "decsc", in: "\x1b7hello\x1b8", want: "hello"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripANSI(tc.in); got != tc.want {
				t.Errorf("StripANSI(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestLogMatcher_SubstringRegexANSIAndPriority(t *testing.T) {
	m, err := NewLogMatcher([]TriggerRule{
		{Name: "compile", Pattern: "Compiling", Label: "Compiling", Priority: 0},
		{Name: "testing", Pattern: "Running tests", Label: "Testing", Priority: 0},
		{Name: "warn", Pattern: "warn", IgnoreCase: true, Label: "Warning", Priority: 10},
		{Name: "fail", Pattern: `^---\s+FAIL:`, Regex: true, Label: "Test failed", Priority: 20},
	})
	if err != nil {
		t.Fatalf("NewLogMatcher() error = %v", err)
	}

	if _, _, ok := m.Active(); ok {
		t.Fatalf("expected no active rule initially")
	}

	// Split chunk across line boundary with ANSI color sequences.
	if m.Feed([]byte("\x1b[36mCompil")) {
		t.Errorf("partial line before newline should not trigger")
	}
	if !m.Feed([]byte("ing\x1b[0m app...\n")) {
		t.Errorf("expected compile rule to trigger on newline")
	}
	_, rule, ok := m.Active()
	if !ok || rule.Name != "compile" {
		t.Fatalf("active = (%v, %+v), want compile", ok, rule)
	}

	// Same priority (0 -> 0) transitions cleanly to next phase.
	if !m.Feed([]byte("Running tests now\r")) {
		t.Errorf("expected testing rule to trigger on CR")
	}
	_, rule, _ = m.Active()
	if rule.Name != "testing" {
		t.Fatalf("active = %q, want testing", rule.Name)
	}

	// Higher priority (20) overrides (0) even with ANSI color codes.
	if !m.Feed([]byte("\x1b[31m--- FAIL:\x1b[0m TestBroken\n")) {
		t.Errorf("expected fail regex rule to trigger")
	}
	_, rule, _ = m.Active()
	if rule.Name != "fail" || rule.EffectiveLabel() != "Test failed" {
		t.Fatalf("active = %+v, want fail / Test failed", rule)
	}

	// Lower priority (10) must NOT downgrade active priority (20).
	if m.Feed([]byte("WARNING: deprecated API\n")) {
		t.Errorf("lower priority warn (10) must not override fail (20)")
	}
	_, rule, _ = m.Active()
	if rule.Name != "fail" {
		t.Fatalf("active downgraded to %q, want fail", rule.Name)
	}
}

func TestLogMatcher_HighestPriorityWinsOnSingleLine(t *testing.T) {
	m, err := NewLogMatcher([]TriggerRule{
		{Name: "warn", Pattern: "WARN", Priority: 10},
		{Name: "error", Pattern: "ERROR", Priority: 20},
	})
	if err != nil {
		t.Fatalf("NewLogMatcher() error = %v", err)
	}

	if !m.Feed([]byte("WARN then ERROR on same line\n")) {
		t.Fatalf("expected trigger")
	}
	_, rule, _ := m.Active()
	if rule.Name != "error" {
		t.Errorf("active = %q, want highest-priority rule error", rule.Name)
	}
}

func TestLogMatcher_ValidationOversizedLineAndRace(t *testing.T) {
	if _, err := NewLogMatcher([]TriggerRule{{Name: "empty", Pattern: ""}}); err == nil {
		t.Fatal("expected error for empty pattern")
	}
	if _, err := NewLogMatcher([]TriggerRule{{Name: "bad", Pattern: "[unclosed", Regex: true}}); err == nil {
		t.Fatal("expected error for invalid regex")
	}

	m, err := NewLogMatcher([]TriggerRule{{Name: "hit", Pattern: "NEEDLE"}})
	if err != nil {
		t.Fatalf("NewLogMatcher() error = %v", err)
	}

	// Giant line exceeding maxLogLineBytes without newline should still be evaluated safely.
	giant := append(bytes.Repeat([]byte("a"), maxLogLineBytes-10), []byte("NEEDLE123456")...)
	if !m.Feed(giant) {
		t.Errorf("expected oversized line flush to match NEEDLE")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			m.Feed([]byte("some output NEEDLE\n"))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_, _, _ = m.Active()
		}
	}()
	wg.Wait()
}

func TestFormatStatusWithLabel(t *testing.T) {
	got := FormatStatusWithLabel("Warning", "go test ./...", 1500*time.Millisecond)
	want := "Warning: go test ./... (1.5s)"
	if got != want {
		t.Errorf("FormatStatusWithLabel() = %q, want %q", got, want)
	}
	if gotEmpty := FormatStatusWithLabel("", "cmd", time.Second); gotEmpty != "Running: cmd (1.0s)" {
		t.Errorf("empty label got %q, want Running: cmd (1.0s)", gotEmpty)
	}
}

func TestLogMatcher_FlushUTF8SplitRegexIgnoreCaseAndEffectiveLabel(t *testing.T) {
	if got := (TriggerRule{Label: "Custom", Name: "n"}).EffectiveLabel(); got != "Custom" {
		t.Errorf("EffectiveLabel(Label) = %q, want Custom", got)
	}
	if got := (TriggerRule{Name: "warn_rule"}).EffectiveLabel(); got != "warn_rule" {
		t.Errorf("EffectiveLabel(Name) = %q, want warn_rule", got)
	}
	if got := (TriggerRule{}).EffectiveLabel(); got != "Running" {
		t.Errorf("EffectiveLabel(empty) = %q, want Running", got)
	}

	m, err := NewLogMatcher([]TriggerRule{
		{Name: "jp_warn", Pattern: "警告", Label: "警告検知", Priority: 5},
		{Name: "re_err", Pattern: `^error:\s+fatal`, Regex: true, IgnoreCase: true, Label: "Fatal", Priority: 15},
	})
	if err != nil {
		t.Fatalf("NewLogMatcher() error = %v", err)
	}

	// Split a multi-byte UTF-8 character across two Feed calls without trailing newline, then Flush().
	jpBytes := []byte("\x1b(B\x1b[33m警告: メモリ不足\x1b[0m")
	splitAt := len("\x1b(B\x1b[33m") + 2 // mid-UTF-8 rune
	if m.Feed(jpBytes[:splitAt]) {
		t.Errorf("partial UTF-8 chunk should not trigger before newline/Flush")
	}
	if m.Feed(jpBytes[splitAt:]) {
		t.Errorf("unterminated line should wait for Flush")
	}
	if !m.Flush() {
		t.Fatalf("Flush() = false, want true for buffered UTF-8 line")
	}
	_, rule, ok := m.Active()
	if !ok || rule.Name != "jp_warn" {
		t.Fatalf("active after Flush = (%v, %+v), want jp_warn", ok, rule)
	}

	// Regex + IgnoreCase with tput sgr0 prefix (\x1b(B\x1b[m).
	if !m.Feed([]byte("\x1b(B\x1b[mERROR:   FATAL crash\n")) {
		t.Fatalf("expected case-insensitive anchored regex to match after nF strip")
	}
	_, rule, _ = m.Active()
	if rule.Name != "re_err" {
		t.Fatalf("active = %q, want re_err", rule.Name)
	}
}

func TestLogMatcher_DrainNotificationsPreservesSameChunkOverrides(t *testing.T) {
	m, err := NewLogMatcher([]TriggerRule{
		{Name: "warn_notify", Pattern: "WARN", Label: "Warn", Priority: 10, Notify: true},
		{Name: "crit_silent", Pattern: "CRIT", Label: "Crit", Priority: 20, Notify: false},
		{Name: "late_notify", Pattern: "LATE", Label: "Late", Priority: 5, Notify: true},
	})
	if err != nil {
		t.Fatalf("NewLogMatcher() error = %v", err)
	}

	// Same chunk hits priority 10 (notify=true) then priority 20 (notify=false).
	// Active() ends on crit_silent, but DrainNotifications() must still return warn_notify.
	if !m.Feed([]byte("WARN first\nCRIT second\nWARN again\n")) {
		t.Fatalf("Feed() = false, want true")
	}
	_, active, ok := m.Active()
	if !ok || active.Name != "crit_silent" {
		t.Fatalf("Active() = (%v, %+v), want crit_silent", ok, active)
	}
	got := m.DrainNotifications()
	if len(got) != 1 || got[0].Name != "warn_notify" {
		t.Fatalf("DrainNotifications() = %+v, want [warn_notify]", got)
	}
	if again := m.DrainNotifications(); len(again) != 0 {
		t.Fatalf("second DrainNotifications() = %+v, want empty", again)
	}

	// Even while a higher-priority rule is active, a lower-priority rule with Notify=true
	// should queue its notification once without overriding the active animation.
	if !m.Feed([]byte("LATE event\n")) {
		t.Fatalf("Feed(LATE) = false, want true because a notification was queued")
	}
	_, active, _ = m.Active()
	if active.Name != "crit_silent" {
		t.Errorf("Active() changed to %q, want crit_silent", active.Name)
	}
	gotLate := m.DrainNotifications()
	if len(gotLate) != 1 || gotLate[0].Name != "late_notify" {
		t.Fatalf("DrainNotifications(late) = %+v, want [late_notify]", gotLate)
	}
}
