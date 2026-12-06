//go:build !unix

package terminal

// CellPixelSize returns safe default character-cell pixel dimensions on non-Unix platforms.
func CellPixelSize(uintptr) (cellW, cellH int, exact bool) {
	return DefaultCellPixelWidth, DefaultCellPixelHeight, false
}
