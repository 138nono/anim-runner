package shell

import (
	"os/exec"
	"strings"
	"testing"
)

func TestParseShell(t *testing.T) {
	if got, err := ParseShell("bash"); err != nil || got != Bash {
		t.Fatalf("ParseShell(bash) = (%q, %v), want (%q, nil)", got, err, Bash)
	}
	if got, err := ParseShell("ZSH"); err != nil || got != Zsh {
		t.Fatalf("ParseShell(ZSH) = (%q, %v), want (%q, nil)", got, err, Zsh)
	}
	if got, err := ParseShell("PowerShell"); err != nil || got != PowerShell {
		t.Fatalf("ParseShell(PowerShell) = (%q, %v), want (%q, nil)", got, err, PowerShell)
	}
	if got, err := ParseShell("pwsh"); err != nil || got != PowerShell {
		t.Fatalf("ParseShell(pwsh) = (%q, %v), want (%q, nil)", got, err, PowerShell)
	}
	if _, err := ParseShell("fish"); err == nil {
		t.Fatal("ParseShell(fish) = nil, want error")
	}
}

func TestGenerateInitScript_BashAndZsh(t *testing.T) {
	bashScript, err := GenerateInitScript(Options{
		Shell:      Bash,
		Commands:   []string{"go", "docker", "go"},
		BinaryPath: "/usr/local/bin/anim-runner",
		ConfigPath: "/home/user/.config/anim-runner/config.toml",
	})
	if err != nil {
		t.Fatalf("GenerateInitScript(bash) error = %v", err)
	}

	for _, want := range []string{
		"unalias go 2>/dev/null || true",
		"go() {",
		"docker() {",
		"[ ! -t 0 ]",
		"command go \"$@\"",
		"ANIM_RUNNER_ACTIVE=1 '/usr/local/bin/anim-runner' --hook --config '/home/user/.config/anim-runner/config.toml' -- go \"$@\"",
	} {
		if !strings.Contains(bashScript, want) {
			t.Errorf("bash script missing %q:\n%s", want, bashScript)
		}
	}

	if strings.Count(bashScript, "go() {") != 1 {
		t.Errorf("duplicate go() function generated:\n%s", bashScript)
	}

	// Verify bash syntax validity directly using `bash -n`.
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(bashScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n rejected generated script: %v\n%s", err, string(out))
	}

	// Verify bash eval succeeds even when a conflicting alias is already defined.
	aliasTest := exec.Command("bash", "-c", "shopt -s expand_aliases; alias go='go -v'; eval \"$1\"; declare -f go >/dev/null", "--", bashScript)
	if out, err := aliasTest.CombinedOutput(); err != nil {
		t.Fatalf("bash eval failed with pre-existing alias: %v\n%s", err, string(out))
	}

	zshScript, err := GenerateInitScript(Options{
		Shell:    Zsh,
		Commands: []string{"go"},
	})
	if err != nil {
		t.Fatalf("GenerateInitScript(zsh) error = %v", err)
	}
	if !strings.Contains(zshScript, "unalias go 2>/dev/null || true") {
		t.Errorf("zsh script should clear alias before defining function:\n%s", zshScript)
	}
}

func TestGenerateInitScript_PowerShell(t *testing.T) {
	psScript, err := GenerateInitScript(Options{
		Shell:      PowerShell,
		Commands:   []string{"go", "docker", "go"},
		BinaryPath: "C:\\Users\\O'Brien\\[dev]\\anim-runner.exe",
		ConfigPath: "C:\\Users\\O\u2019Brien\\.config\\anim-runner\\config.toml",
	})
	if err != nil {
		t.Fatalf("GenerateInitScript(powershell) error = %v", err)
	}

	for _, want := range []string{
		"# anim-runner powershell shell hooks",
		"Remove-Item -Path 'Alias:go' -Force -ErrorAction SilentlyContinue",
		"function global:go {",
		"function global:docker {",
		"Get-Command -Name 'go' -CommandType Application",
		`Test-Path -LiteralPath 'C:\Users\O''Brien\[dev]\anim-runner.exe' -PathType Leaf`,
		"[Console]::IsInputRedirected -or [Console]::IsOutputRedirected -or [Console]::IsErrorRedirected",
		"$MyInvocation.ExpectingInput",
		"($MyInvocation.PipelineLength -gt 1)",
		"$__anim_prefix = @('--hook', '--config', 'C:\\Users\\O\u2019\u2019Brien\\.config\\anim-runner\\config.toml', '--', 'go')",
		"& $__anim_bin_path @__anim_prefix @args",
	} {
		if !strings.Contains(psScript, want) {
			t.Errorf("powershell script missing %q:\n%s", want, psScript)
		}
	}

	// Neither trailing LASTEXITCODE assignment nor a finally block may run after
	// the native command, as either would clobber $? to $true (breaking `&&` in PS 7).
	for _, forbidden := range []string{"$global:LASTEXITCODE = $__anim_exit", "Remove-Item -Path 'Env:ANIM_RUNNER_ACTIVE'", "} finally {"} {
		if strings.Contains(psScript, forbidden) {
			t.Errorf("powershell hook must not contain %q:\n%s", forbidden, psScript)
		}
	}

	if strings.Count(psScript, "function global:go {") != 1 {
		t.Errorf("duplicate global:go function generated:\n%s", psScript)
	}

	// Bare binary name (no path separators) must resolve via PATH rather than
	// Test-Path against a same-named file in the current directory.
	bareScript, err := GenerateInitScript(Options{
		Shell:    PowerShell,
		Commands: []string{"go"},
	})
	if err != nil {
		t.Fatalf("GenerateInitScript(powershell bare bin) error = %v", err)
	}
	if strings.Contains(bareScript, "Test-Path -LiteralPath") {
		t.Errorf("bare binary name should not use Test-Path against cwd:\n%s", bareScript)
	}
	if !strings.Contains(bareScript, "Get-Command -Name 'anim-runner' -CommandType Application") {
		t.Errorf("bare binary name missing PATH Get-Command lookup:\n%s", bareScript)
	}
}

func TestGenerateInitScript_RejectsUnsafeCommandName(t *testing.T) {
	for _, sh := range []Shell{Bash, Zsh, PowerShell} {
		if _, err := GenerateInitScript(Options{
			Shell:    sh,
			Commands: []string{"go; rm -rf /"},
		}); err == nil {
			t.Fatalf("expected error for unsafe command name on %s, got nil", sh)
		}
	}
}
