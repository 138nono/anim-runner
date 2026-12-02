package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseCLI(t *testing.T) {
	t.Run("double dash separates runner flags and child flags", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, err := parseCLI([]string{"--height", "8", "--no-anim", "--", "go", "test", "-v", "./..."}, &stderr)
		if err != nil {
			t.Fatalf("parseCLI() error = %v", err)
		}
		if cfg.heightRows != 8 || !cfg.noAnim {
			t.Errorf("flags not parsed: %+v", cfg)
		}
		if cfg.command != "go" {
			t.Errorf("command = %q, want go", cfg.command)
		}
		wantArgs := []string{"test", "-v", "./..."}
		if len(cfg.cmdArgs) != len(wantArgs) {
			t.Fatalf("cmdArgs = %v, want %v", cfg.cmdArgs, wantArgs)
		}
		for i, want := range wantArgs {
			if cfg.cmdArgs[i] != want {
				t.Errorf("cmdArgs[%d] = %q, want %q", i, cfg.cmdArgs[i], want)
			}
		}
	})

	t.Run("missing command returns error", func(t *testing.T) {
		var stderr bytes.Buffer
		if _, err := parseCLI([]string{"--no-anim"}, &stderr); err == nil {
			t.Fatal("parseCLI() = nil, want error for missing command")
		}
	})

	t.Run("version flag prints version", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := runMain([]string{"--version"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if !strings.Contains(stdout.String(), "anim-runner") {
			t.Errorf("version output = %q", stdout.String())
		}
	})
}
