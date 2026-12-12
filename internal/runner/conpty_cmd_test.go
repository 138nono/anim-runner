package runner

import (
	"errors"
	"testing"
	"unicode/utf16"
)

func TestBuildWindowsLaunchSpec(t *testing.T) {
	t.Run("direct executable with spaces and quotes", func(t *testing.T) {
		app, cmdLine, err := buildWindowsLaunchSpec(
			`C:\Program Files\Go\bin\go.exe`,
			[]string{"test", "-run", `Test "Quoted" Path\`, ""},
			`C:\Windows\System32\cmd.exe`,
		)
		if err != nil {
			t.Fatalf("buildWindowsLaunchSpec() error = %v", err)
		}
		if app != `C:\Program Files\Go\bin\go.exe` {
			t.Errorf("app = %q", app)
		}
		want := `"C:\Program Files\Go\bin\go.exe" test -run "Test \"Quoted\" Path\\" ""`
		if cmdLine != want {
			t.Errorf("cmdLine = %q, want %q", cmdLine, want)
		}
	})

	t.Run("batch cmd script quotes metacharacters via ComSpec /d /s /c", func(t *testing.T) {
		app, cmdLine, err := buildWindowsLaunchSpec(
			`C:\Program Files\nodejs\npm.CMD`,
			[]string{"run", "build", "--", "--url=https://example.com?a=1&b=2", "^1.0.0", "(unit)", "a|b", `dir with space\`},
			`C:\Windows\System32\cmd.exe`,
		)
		if err != nil {
			t.Fatalf("buildWindowsLaunchSpec() error = %v", err)
		}
		if app != `C:\Windows\System32\cmd.exe` {
			t.Errorf("app = %q", app)
		}
		want := `C:\Windows\System32\cmd.exe /d /s /c ""C:\Program Files\nodejs\npm.CMD" run build -- "--url=https://example.com?a=1&b=2" "^1.0.0" "(unit)" "a|b" "dir with space\\""`
		if cmdLine != want {
			t.Errorf("cmdLine = %q, want %q", cmdLine, want)
		}
	})

	t.Run("batch script rejects unquotable BatBadBut characters", func(t *testing.T) {
		for _, badArg := range []string{
			`a"b&calc`,
			`%PATH%`,
			"line1\nline2",
			"line1\rline2",
			"null\x00byte",
		} {
			_, _, err := buildWindowsLaunchSpec(`C:\tools\npm.cmd`, []string{badArg}, `C:\Windows\System32\cmd.exe`)
			if !errors.Is(err, errUnsafeBatchArg) {
				t.Errorf("arg %q: error = %v, want errUnsafeBatchArg", badArg, err)
			}
		}
	})

	t.Run("batch script defaults to cmd.exe when ComSpec empty", func(t *testing.T) {
		app, cmdLine, err := buildWindowsLaunchSpec(`C:\tools\build.bat`, []string{"all"}, "")
		if err != nil {
			t.Fatalf("buildWindowsLaunchSpec() error = %v", err)
		}
		if app != "cmd.exe" {
			t.Errorf("app = %q, want cmd.exe", app)
		}
		want := `cmd.exe /d /s /c "C:\tools\build.bat all"`
		if cmdLine != want {
			t.Errorf("cmdLine = %q, want %q", cmdLine, want)
		}
	})
}

func TestBuildWindowsEnvBlock(t *testing.T) {
	block := buildWindowsEnvBlock([]string{
		"PATH=C:\\Windows",
		"anim_runner_active=0",
		"BAD\x00ENTRY=1",
		"FOO=bar",
		"=C:=C:\\Users\\dev",
		"alpha=1",
	})

	if len(block) < 2 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatalf("env block must end with double NUL: %v", block)
	}

	var entries []string
	start := 0
	for i := 0; i < len(block)-1; i++ {
		if block[i] == 0 {
			entries = append(entries, string(utf16.Decode(block[start:i])))
			start = i + 1
		}
	}

	want := []string{
		"=C:=C:\\Users\\dev",
		"alpha=1",
		"ANIM_RUNNER_ACTIVE=1",
		"FOO=bar",
		"PATH=C:\\Windows",
	}
	if len(entries) != len(want) {
		t.Fatalf("entries = %v, want %v", entries, want)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entries[%d] = %q, want %q", i, entries[i], want[i])
		}
	}
}
