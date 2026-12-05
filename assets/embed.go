package assets

import (
	_ "embed"

	"github.com/138nono/anim-runner/internal/state"
)

//go:embed default_running.gif
var defaultRunningGIF []byte

//go:embed default_long_running.gif
var defaultLongRunningGIF []byte

//go:embed default_success.gif
var defaultSuccessGIF []byte

//go:embed default_failure.gif
var defaultFailureGIF []byte

// DefaultGIF returns the embedded original pixel-art GIF bytes for the given state.
func DefaultGIF(s state.State) []byte {
	switch s {
	case state.LongRunning:
		return defaultLongRunningGIF
	case state.Success:
		return defaultSuccessGIF
	case state.Failure:
		return defaultFailureGIF
	default:
		return defaultRunningGIF
	}
}
