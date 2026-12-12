package runner

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"
)

// errUnsafeBatchArg is returned when a .bat/.cmd argument contains characters
// that cmd.exe cannot safely quote (preventing BatBadBut / CVE-2024-24576).
var errUnsafeBatchArg = errors.New("unsafe argument for Windows batch script")

// isWindowsBatchFile reports whether path refers to a Windows batch script
// (.bat or .cmd) that must be launched through cmd.exe rather than directly via
// CreateProcessW's lpApplicationName.
func isWindowsBatchFile(path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	return strings.HasSuffix(lower, ".bat") || strings.HasSuffix(lower, ".cmd")
}

// buildWindowsLaunchSpec prepares the application path and full command line
// for CreateProcessW. Regular executables are launched directly; .bat/.cmd
// scripts are wrapped via `cmd.exe /d /s /c "..."` with strict cmd.exe
// metacharacter quoting and rejection of unquotable characters.
func buildWindowsLaunchSpec(resolvedPath string, args []string, comSpec string) (appName, cmdLine string, err error) {
	if !isWindowsBatchFile(resolvedPath) {
		fullArgs := make([]string, 0, 1+len(args))
		fullArgs = append(fullArgs, resolvedPath)
		fullArgs = append(fullArgs, args...)
		return resolvedPath, composeWindowsCommandLine(fullArgs), nil
	}

	quotedPath, err := escapeWindowsBatchArg(resolvedPath)
	if err != nil {
		return "", "", fmt.Errorf("batch path: %w", err)
	}
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quotedPath)
	for _, arg := range args {
		q, qerr := escapeWindowsBatchArg(arg)
		if qerr != nil {
			return "", "", qerr
		}
		parts = append(parts, q)
	}

	shellPath := strings.TrimSpace(comSpec)
	if shellPath == "" {
		shellPath = "cmd.exe"
	}
	inner := strings.Join(parts, " ")
	// With `/d /s /c`, cmd.exe disables AutoRun and strips only the outermost
	// pair of quotes around the command string while preserving inner quoting.
	return shellPath, escapeWindowsArg(shellPath) + ` /d /s /c "` + inner + `"`, nil
}

// escapeWindowsBatchArg safely quotes an argument destined for `cmd.exe /d /s /c`.
// Characters that break out of cmd.exe quoting or trigger environment expansion
// (`"`, `%`, `\r`, `\n`, `\x00`) are rejected outright (BatBadBut mitigation),
// while shell metacharacters (`&`, `|`, `<`, `>`, `(`, `)`, `^`, `!`, `;`, `,`, `=`)
// and whitespace are enclosed in double quotes.
func escapeWindowsBatchArg(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("%w: contains control newline or NUL", errUnsafeBatchArg)
	}
	if strings.ContainsAny(s, `"%`) {
		return "", fmt.Errorf("%w: contains '\"' or '%%' which cannot be safely passed to cmd.exe", errUnsafeBatchArg)
	}
	if len(s) == 0 {
		return `""`, nil
	}
	if !strings.ContainsAny(s, " \t&|<>()^!;=,") {
		return s, nil
	}

	// Double any trailing backslashes so a closing `"` is not escaped when the
	// batch script forwards the argument to a C runtime executable.
	trailingSlashes := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		trailingSlashes++
	}
	var sb strings.Builder
	sb.Grow(len(s) + trailingSlashes + 2)
	sb.WriteByte('"')
	sb.WriteString(s)
	for i := 0; i < trailingSlashes; i++ {
		sb.WriteByte('\\')
	}
	sb.WriteByte('"')
	return sb.String(), nil
}

// composeWindowsCommandLine escapes and joins argv using standard Win32
// CommandLineToArgvW rules.
func composeWindowsCommandLine(args []string) string {
	var sb strings.Builder
	for i, arg := range args {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(escapeWindowsArg(arg))
	}
	return sb.String()
}

// escapeWindowsArg quotes a single argument according to Microsoft's
// CommandLineToArgvW parsing rules (matching golang.org/x/sys/windows.EscapeArg).
func escapeWindowsArg(s string) string {
	if len(s) == 0 {
		return `""`
	}
	needsQuote := false
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '"' {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return s
	}

	var sb strings.Builder
	sb.Grow(len(s) + 4)
	sb.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			slashes++
		case '"':
			for j := 0; j < slashes*2+1; j++ {
				sb.WriteByte('\\')
			}
			sb.WriteByte('"')
			slashes = 0
		default:
			for j := 0; j < slashes; j++ {
				sb.WriteByte('\\')
			}
			slashes = 0
			sb.WriteByte(s[i])
		}
	}
	for j := 0; j < slashes*2; j++ {
		sb.WriteByte('\\')
	}
	sb.WriteByte('"')
	return sb.String()
}

// buildWindowsEnvBlock builds a double-NUL-terminated, Win32-sorted UTF-16
// environment block suitable for CreateProcessW with CREATE_UNICODE_ENVIRONMENT,
// ensuring ANIM_RUNNER_ACTIVE=1 is present without duplicate keys (case-insensitive).
func buildWindowsEnvBlock(baseEnv []string) []uint16 {
	entries := make([]string, 0, len(baseEnv)+1)
	foundActive := false
	for _, kv := range baseEnv {
		if strings.IndexByte(kv, 0) >= 0 {
			continue
		}
		if eq := strings.IndexByte(kv, '='); eq > 0 && strings.EqualFold(kv[:eq], "ANIM_RUNNER_ACTIVE") {
			if !foundActive {
				entries = append(entries, "ANIM_RUNNER_ACTIVE=1")
				foundActive = true
			}
			continue
		}
		entries = append(entries, kv)
	}
	if !foundActive {
		entries = append(entries, "ANIM_RUNNER_ACTIVE=1")
	}

	// Per Win32 CreateProcessW documentation, environment blocks must be sorted
	// case-insensitively by variable name, with hidden drive entries (`=C:=...`)
	// ordered first.
	sort.SliceStable(entries, func(i, j int) bool {
		ki := windowsEnvKey(entries[i])
		kj := windowsEnvKey(entries[j])
		hi := strings.HasPrefix(entries[i], "=")
		hj := strings.HasPrefix(entries[j], "=")
		if hi != hj {
			return hi
		}
		return ki < kj
	})

	totalRunes := 1 // trailing NUL terminator
	for _, e := range entries {
		totalRunes += len(e) + 1
	}
	block := make([]uint16, 0, totalRunes)
	for _, e := range entries {
		block = append(block, utf16.Encode([]rune(e))...)
		block = append(block, 0)
	}
	block = append(block, 0)
	return block
}

func windowsEnvKey(entry string) string {
	start := 0
	if strings.HasPrefix(entry, "=") {
		start = 1
	}
	if eq := strings.IndexByte(entry[start:], '='); eq >= 0 {
		return strings.ToUpper(entry[:start+eq])
	}
	return strings.ToUpper(entry)
}
