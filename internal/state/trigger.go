package state

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// maxLogLineBytes caps an unterminated line buffer to keep memory O(1) on giant
// single-line outputs. Keywords or escape sequences straddling this 16 KiB
// boundary may be split as a deliberate trade-off against unbounded buffering.
const maxLogLineBytes = 16 * 1024

// TriggerRule defines a log keyword/regex rule that dynamically switches the
// active running animation and status label when matched in child output.
type TriggerRule struct {
	Name       string
	Pattern    string
	Regex      bool
	IgnoreCase bool
	Label      string
	GIFPath    string
	Priority   int
	Notify     bool
}

// EffectiveLabel returns the display label for the rule, falling back to Name
// or "Running" when Label is omitted.
func (r TriggerRule) EffectiveLabel() string {
	if lbl := strings.TrimSpace(r.Label); lbl != "" {
		return lbl
	}
	if name := strings.TrimSpace(r.Name); name != "" {
		return name
	}
	return "Running"
}

type compiledTrigger struct {
	rule      TriggerRule
	re        *regexp.Regexp
	lowerSub  string
	substring string
}

func (c *compiledTrigger) match(line string, lowerLine *string) bool {
	if c.re != nil {
		return c.re.MatchString(line)
	}
	if c.rule.IgnoreCase {
		if *lowerLine == "" {
			*lowerLine = strings.ToLower(line)
		}
		return strings.Contains(*lowerLine, c.lowerSub)
	}
	return strings.Contains(line, c.substring)
}

// LogMatcher incrementally scans child PTY output lines (with ANSI escape
// sequences stripped) against compiled TriggerRules in a thread-safe manner.
type LogMatcher struct {
	mu              sync.Mutex
	rules           []compiledTrigger
	buf             []byte
	activeIdx       int
	currentPriority int
	notified        map[int]bool
	pendingNotifies []TriggerRule
}

// NewLogMatcher validates and compiles rules into a LogMatcher.
func NewLogMatcher(rules []TriggerRule) (*LogMatcher, error) {
	compiled := make([]compiledTrigger, 0, len(rules))
	for i, rule := range rules {
		if rule.Pattern == "" {
			return nil, fmt.Errorf("rule[%d] (%q): pattern must not be empty", i, rule.Name)
		}
		ct := compiledTrigger{rule: rule}
		if rule.Regex {
			expr := rule.Pattern
			if rule.IgnoreCase {
				expr = "(?i)" + expr
			}
			re, err := regexp.Compile(expr)
			if err != nil {
				return nil, fmt.Errorf("rule[%d] (%q): invalid regex %q: %w", i, rule.Name, rule.Pattern, err)
			}
			ct.re = re
		} else if rule.IgnoreCase {
			ct.lowerSub = strings.ToLower(rule.Pattern)
		} else {
			ct.substring = rule.Pattern
		}
		compiled = append(compiled, ct)
	}

	return &LogMatcher{
		rules:     compiled,
		activeIdx: -1,
	}, nil
}

// Feed ingests a chunk of child output, splits on line boundaries ('\n' and '\r'),
// strips ANSI escape sequences, and evaluates matching rules. It returns true
// when the active trigger rule changed.
func (m *LogMatcher) Feed(chunk []byte) bool {
	if m == nil || len(m.rules) == 0 || len(chunk) == 0 {
		return false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	changed := false
	for _, b := range chunk {
		if b == '\n' || b == '\r' {
			if len(m.buf) > 0 {
				if m.evalLineLocked(string(m.buf)) {
					changed = true
				}
				m.buf = m.buf[:0]
			}
			continue
		}
		m.buf = append(m.buf, b)
		if len(m.buf) >= maxLogLineBytes {
			if m.evalLineLocked(string(m.buf)) {
				changed = true
			}
			m.buf = m.buf[:0]
		}
	}
	return changed
}

// Flush evaluates any buffered trailing line that did not end with '\n' or '\r'.
func (m *LogMatcher) Flush() bool {
	if m == nil || len(m.rules) == 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.buf) == 0 {
		return false
	}
	changed := m.evalLineLocked(string(m.buf))
	m.buf = m.buf[:0]
	return changed
}

// Active returns the currently matched rule index and TriggerRule, or (-1, zero, false)
// when no rule has matched yet.
func (m *LogMatcher) Active() (int, TriggerRule, bool) {
	if m == nil {
		return -1, TriggerRule{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.activeIdx < 0 || m.activeIdx >= len(m.rules) {
		return -1, TriggerRule{}, false
	}
	return m.activeIdx, m.rules[m.activeIdx].rule, true
}

// DrainNotifications returns and clears any newly matched TriggerRules with
// Notify enabled since the last drain. Each rule index is emitted at most once
// for the lifetime of the LogMatcher.
func (m *LogMatcher) DrainNotifications() []TriggerRule {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.pendingNotifies) == 0 {
		return nil
	}
	out := m.pendingNotifies
	m.pendingNotifies = nil
	return out
}

func (m *LogMatcher) evalLineLocked(raw string) bool {
	clean := StripANSI(raw)
	if clean == "" {
		return false
	}

	var lowerClean string
	bestIdx := -1
	bestPriority := 0
	notifyQueued := false
	for i := range m.rules {
		if !m.rules[i].match(clean, &lowerClean) {
			continue
		}
		if m.rules[i].rule.Notify && !m.notified[i] {
			if m.notified == nil {
				m.notified = make(map[int]bool)
			}
			m.notified[i] = true
			m.pendingNotifies = append(m.pendingNotifies, m.rules[i].rule)
			notifyQueued = true
		}
		p := m.rules[i].rule.Priority
		if bestIdx < 0 || p > bestPriority {
			bestIdx = i
			bestPriority = p
		}
	}
	if bestIdx < 0 {
		return notifyQueued
	}
	if m.activeIdx >= 0 && bestPriority < m.currentPriority {
		return notifyQueued
	}
	if bestIdx == m.activeIdx {
		return notifyQueued
	}
	m.activeIdx = bestIdx
	m.currentPriority = bestPriority
	return true
}

// StripANSI removes ANSI CSI, OSC, DCS/APC/PM/SOS, nF (e.g. ESC ( B from tput sgr0),
// and 2-byte ESC escape sequences from s.
func StripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}

	var out bytes.Buffer
	out.Grow(len(s))

	i := 0
	for i < len(s) {
		if s[i] != 0x1b {
			out.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			break
		}
		next := s[i+1]
		switch next {
		case '[':
			// CSI: ESC [ <params> <final 0x40..0x7E>
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j
		case ']':
			// OSC: ESC ] ... (BEL | ESC \)
			j := i + 2
			for j < len(s) {
				if s[j] == 0x07 {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		case 'P', '_', '^', 'X':
			// DCS / APC / PM / SOS: ESC <type> ... ESC \
			j := i + 2
			for j < len(s) {
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		default:
			if next >= 0x20 && next <= 0x2f {
				// nF escape sequence: ESC <0x20..0x2F>+ <0x30..0x7E> (e.g. ESC ( B)
				j := i + 2
				for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
					j++
				}
				if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
					j++
				}
				i = j
			} else {
				// 2-byte escape sequence (e.g. ESC 7, ESC 8, ESC c).
				i += 2
			}
		}
	}
	return out.String()
}
