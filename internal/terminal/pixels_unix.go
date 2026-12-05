//go:build unix

package terminal

import "golang.org/x/sys/unix"

// CellPixelSize queries TIOCGWINSZ for the pixel dimensions of a single
// character cell. When the terminal does not report pixel dimensions (0x0),
// safe defaults are returned with exact=false.
func CellPixelSize(fd uintptr) (cellW, cellH int, exact bool) {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err == nil && ws.Col > 0 && ws.Row > 0 && ws.Xpixel > 0 && ws.Ypixel > 0 {
		cw := int(ws.Xpixel) / int(ws.Col)
		ch := int(ws.Ypixel) / int(ws.Row)
		if cw >= 4 && ch >= 8 {
			return cw, ch, true
		}
	}
	return DefaultCellPixelWidth, DefaultCellPixelHeight, false
}
