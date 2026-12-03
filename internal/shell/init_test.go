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

func TestGenerateInitScript_RejectsUnsafeCommandName(t *testing.T) {
	if _, err := GenerateInitScript(Options{
		Shell:    Bash,
		Commands: []string{"go; rm -rf /"},
	}); err == nil {
		t.Fatal("expected error for unsafe command name, got nil")
	}
}
