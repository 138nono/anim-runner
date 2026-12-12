package runner

import (
	"strings"
	"unicode/utf16"
)

// isWindowsBatchFile reports whether path refers to a Windows batch script
// (.bat or .cmd) that must be launched through cmd.exe rather than directly via
// CreateProcessW's lpApplicationName.
func isWindowsBatchFile(path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	return strings.HasSuffix(lower, ".bat") || strings.HasSuffix(lower, ".cmd")
}

// buildWindowsLaunchSpec prepares the application path and full command line
// for CreateProcessW. Regular executables are launched directly; .bat/.cmd
// scripts are wrapped via `cmd.exe /d /s /c "..."` so paths and arguments
// containing spaces or quotes remain intact.
func buildWindowsLaunchSpec(resolvedPath string, args []string, comSpec string) (appName, cmdLine string) {
	fullArgs := make([]string, 0, 1+len(args))
	fullArgs = append(fullArgs, resolvedPath)
	fullArgs = append(fullArgs, args...)

	if !isWindowsBatchFile(resolvedPath) {
		return resolvedPath, composeWindowsCommandLine(fullArgs)
	}

	shellPath := strings.TrimSpace(comSpec)
	if shellPath == "" {
		shellPath = "cmd.exe"
	}
	inner := composeWindowsCommandLine(fullArgs)
	// With `/s`, cmd.exe strips only the outermost pair of quotes around the
	// command string while preserving all inner quoting.
	return shellPath, escapeWindowsArg(shellPath) + ` /d /s /c "` + inner + `"`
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

// buildWindowsEnvBlock builds a double-NUL-terminated UTF-16 environment block
// suitable for CreateProcessW with CREATE_UNICODE_ENVIRONMENT, ensuring
// ANIM_RUNNER_ACTIVE=1 is present without duplicate keys (case-insensitive).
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
