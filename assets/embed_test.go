package assets

import (
	"bytes"
	"image/gif"
	"testing"

	"github.com/138nono/anim-runner/internal/state"
)

func TestDefaultGIFsAreValid(t *testing.T) {
	for _, s := range []state.State{state.Running, state.LongRunning, state.Success, state.Failure} {
		data := DefaultGIF(s)
		if len(data) == 0 {
			t.Fatalf("DefaultGIF(%q) is empty", s)
		}
		decoded, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("DefaultGIF(%q) decode failed: %v", s, err)
		}
		if len(decoded.Image) < 2 {
			t.Errorf("DefaultGIF(%q) has %d frame(s), want animated GIF with >=2 frames", s, len(decoded.Image))
		}
	}
}
