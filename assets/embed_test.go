package assets

import (
	"bytes"
	"image/gif"
	"testing"

	"github.com/138nono/anim-runner/internal/state"
)

func TestDefaultGIFsAreValidAndDistinct(t *testing.T) {
	states := state.All()
	seen := make(map[state.State][]byte, len(states))

	for _, s := range states {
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
		for prevState, prevData := range seen {
			if bytes.Equal(data, prevData) {
				t.Errorf("DefaultGIF(%q) has identical bytes to DefaultGIF(%q)", s, prevState)
			}
		}
		seen[s] = data
	}
}
