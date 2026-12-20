//go:build unix

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/138nono/anim-runner/internal/terminal"
	"github.com/creack/pty"
)

func TestPreviewSubcommand_DA1AutoDetection(t *testing.T) {
	tests := []struct {
		name      string
		da1Reply  string
		wantSixel bool
	}{
		{
			name:      "IDE integrated terminal with enableImages true selects sixel",
			da1Reply:  "\x1b[?1;2;4c",
			wantSixel: true,
		},
		{
			name:      "IDE integrated terminal with enableImages false falls back to halfblock",
			da1Reply:  "\x1b[?1;2c",
			wantSixel: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("TERM_PROGRAM", "vscode")
			t.Setenv("VSCODE_INJECTION", "1")
			t.Setenv("WT_SESSION", "")
			t.Setenv("KITTY_WINDOW_ID", "")
			t.Setenv("TMUX", "")
			t.Setenv("STY", "")
			t.Setenv("ZELLIJ", "")
			t.Setenv("CI", "")
			t.Setenv("ANIM_RUNNER_DISABLE", "")

			ptmx, tty, err := pty.Open()
			if err != nil {
				t.Fatalf("pty.Open() error = %v", err)
			}
			defer func() {
				_ = ptmx.Close()
				_ = tty.Close()
			}()

			// Collect all PTY output while responding to the DA1 query once.
			outputCh := make(chan string, 1)
			go func() {
				var all bytes.Buffer
				buf := make([]byte, 4096)
				replied := false
				for {
					n, rerr := ptmx.Read(buf)
					if n > 0 {
						all.Write(buf[:n])
						if !replied && bytes.Contains(all.Bytes(), []byte(terminal.DA1Query)) {
							replied = true
							_, _ = ptmx.Write([]byte(tc.da1Reply))
						}
					}
					if rerr != nil {
						break
					}
				}
				outputCh <- all.String()
			}()

			var stderr bytes.Buffer
			res := runPreviewSubcommandWithStdin(
				[]string{"--state", "running", "--duration", "25ms"},
				tty,
				tty,
				&stderr,
			)
			_ = tty.Close()
			gotOut := <-outputCh

			if res.Code != 0 {
				t.Fatalf("preview exit code = %d, stderr = %q", res.Code, stderr.String())
			}
			hasSixel := strings.Contains(gotOut, "\x1bP0;1;q")
			if hasSixel != tc.wantSixel {
				t.Errorf("preview emitted Sixel = %v, want %v (stderr=%q)", hasSixel, tc.wantSixel, stderr.String())
			}
		})
	}

	// Non-TTY stdout must never attempt DA1 probing.
	var out, errBuf bytes.Buffer
	res := runPreviewSubcommandWithStdin([]string{"--state", "running", "--duration", "15ms"}, io.NopCloser(strings.NewReader("")), &out, &errBuf)
	if res.Code != 0 {
		t.Fatalf("non-TTY preview exit code = %d, stderr = %q", res.Code, errBuf.String())
	}
}
