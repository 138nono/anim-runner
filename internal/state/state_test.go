package state

import (
	"testing"
	"time"
)

func TestFromExitCode(t *testing.T) {
	if got := FromExitCode(0); got != Success {
		t.Fatalf("FromExitCode(0) = %q, want %q", got, Success)
	}
	if got := FromExitCode(1); got != Failure {
		t.Fatalf("FromExitCode(1) = %q, want %q", got, Failure)
	}
	if got := FromExitCode(130); got != Failure {
		t.Fatalf("FromExitCode(130) = %q, want %q", got, Failure)
	}
}

func TestStateValid(t *testing.T) {
	for _, s := range []State{Running, Success, Failure} {
		if !s.Valid() {
			t.Errorf("State(%q).Valid() = false, want true", s)
		}
	}
	if State("unknown").Valid() {
		t.Errorf("State(\"unknown\").Valid() = true, want false")
	}
}

func TestFormatStatus(t *testing.T) {
	tests := []struct {
		name     string
		state    State
		cmd      string
		elapsed  time.Duration
		exitCode int
		want     string
	}{
		{
			name:    "running",
			state:   Running,
			cmd:     "go test ./...",
			elapsed: 1250 * time.Millisecond,
			want:    "Running: go test ./... (1.2s)",
		},
		{
			name:    "success",
			state:   Success,
			cmd:     "go build",
			elapsed: 400 * time.Millisecond,
			want:    "Success: go build (0.4s)",
		},
		{
			name:     "failure",
			state:    Failure,
			cmd:      "go test",
			elapsed:  2100 * time.Millisecond,
			exitCode: 2,
			want:     "Failed (exit 2): go test (2.1s)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatStatus(tc.state, tc.cmd, tc.elapsed, tc.exitCode)
			if got != tc.want {
				t.Errorf("FormatStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRemainingMinRunning(t *testing.T) {
	if got := RemainingMinRunning(50*time.Millisecond, 250*time.Millisecond); got != 200*time.Millisecond {
		t.Fatalf("got %v, want 200ms", got)
	}
	if got := RemainingMinRunning(300*time.Millisecond, 250*time.Millisecond); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
	if got := RemainingMinRunning(10*time.Millisecond, 0); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
}
