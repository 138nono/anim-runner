package terminal

import (
	"bytes"
	"os"
	"strings"
	"time"
)

const (
	// DA1Query is the VT100/VT220 Primary Device Attributes query sequence.
	DA1Query = "\x1b[c"
	// DefaultDA1Timeout caps how long ProbeSixel waits for a DA1 response on
	// local terminals so unresponsive terminals never noticeably delay startup.
	DefaultDA1Timeout = 50 * time.Millisecond
	// DefaultSSHDA1Timeout is used when SSH session variables are present so
	// higher-RTT links do not time out prematurely and leak late DA1 replies.
	DefaultSSHDA1Timeout = 200 * time.Millisecond

	maxDA1ResponseBytes = 256
)

// DA1TimeoutForEnv returns the recommended DA1 probe timeout for the current
// environment: DefaultSSHDA1Timeout when running over SSH (SSH_CONNECTION,
// SSH_TTY, or SSH_CLIENT is set), and DefaultDA1Timeout locally.
func DA1TimeoutForEnv(lookupEnv func(string) (string, bool)) time.Duration {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	for _, key := range []string{"SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		if v, ok := lookupEnv(key); ok && strings.TrimSpace(v) != "" {
			return DefaultSSHDA1Timeout
		}
	}
	return DefaultDA1Timeout
}

var da1Prefix = []byte("\x1b[?")

// ParseDA1Sixel scans buf for a complete 7-bit Primary Device Attributes
// response (`ESC [ ? Ps ; Ps ; ... c`) and reports whether a complete response
// was found and whether its feature parameters advertise Sixel support (`4`).
//
// Per DEC STD 070 / ECMA-48, the first parameter identifies the terminal
// conformance class (e.g. 1, 61, 62, 63, 64, 65) and subsequent parameters list
// optional extensions (`4` = Sixel graphics). Unrelated bytes or other CSI
// sequences preceding the DA1 response are safely skipped.
func ParseDA1Sixel(buf []byte) (found bool, hasSixel bool) {
	offset := 0
	for offset < len(buf) {
		rel := bytes.Index(buf[offset:], da1Prefix)
		if rel < 0 {
			return false, false
		}
		start := offset + rel + len(da1Prefix)
		i := start
		valid := true
		for i < len(buf) {
			b := buf[i]
			if b == 'c' {
				return true, da1ParamsHaveSixel(buf[start:i])
			}
			if (b < '0' || b > '9') && b != ';' {
				valid = false
				break
			}
			i++
		}
		if valid {
			// Reached end of buffer with valid digits/semicolons: wait for more bytes.
			return false, false
		}
		// Encountered a non-DA1 CSI sequence (e.g. DECRPM `\x1b[?1004;1$y`);
		// resume scanning after this prefix in case a real DA1 follows.
		offset = start
	}
	return false, false
}

func da1ParamsHaveSixel(params []byte) bool {
	// Split on ';' without allocating; require at least conformance class + 1 feature param.
	paramIdx := 0
	tokStart := 0
	for i := 0; i <= len(params); i++ {
		if i < len(params) && params[i] != ';' {
			continue
		}
		if paramIdx >= 1 && isDecimalFour(params[tokStart:i]) {
			return true
		}
		paramIdx++
		tokStart = i + 1
	}
	return false
}

func isDecimalFour(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	// Accept "4" (and leading-zero forms like "04") while rejecting "14", "40", "42", etc.
	i := 0
	for i < len(b)-1 && b[i] == '0' {
		i++
	}
	return i == len(b)-1 && b[i] == '4'
}
