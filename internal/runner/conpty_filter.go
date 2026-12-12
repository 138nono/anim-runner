package runner

import (
	"bytes"
	"strconv"
	"strings"
)

type conptyFilterState int

const (
	cfStateNormal conptyFilterState = iota
	cfStateEsc
	cfStateEscCharset
	cfStateCSI
	cfStateOSC
	cfStateOSCEsc
)

const (
	maxConPTYSeqBytes     = 4096
	maxConPTYSpaceExpand  = 256
	maxConPTYNewlineCount = 16
)

// conptyOutputFilter normalizes VT escape sequences emitted by Windows ConPTY
// so that child logs preserve ANSI SGR colors and progress-bar overwrites
// without clearing terminal scrollback history, hijacking the window title,
// flickering cursor visibility, or breaking FooterRegion's relative row tracking.
type conptyOutputFilter struct {
	state     conptyFilterState
	seqBuf    []byte
	hasOutput bool
	lastRow   int
	curCol    int
	onDSR     func()
}

func newConPTYOutputFilter(onDSR func()) *conptyOutputFilter {
	return &conptyOutputFilter{
		lastRow: 1,
		curCol:  1,
		onDSR:   onDSR,
	}
}

// Filter processes an incoming ConPTY byte chunk and returns normalized bytes
// safe to feed to LogMatcher and FooterRegion.WriteOutput. Incomplete escape
// sequences split across read boundaries are buffered until the next Filter call.
func (f *conptyOutputFilter) Filter(chunk []byte) []byte {
	if len(chunk) == 0 {
		return nil
	}

	var out bytes.Buffer
	out.Grow(len(chunk))

	for _, b := range chunk {
		switch f.state {
		case cfStateNormal:
			if b == 0x1b {
				f.state = cfStateEsc
				f.seqBuf = append(f.seqBuf[:0], b)
				continue
			}
			f.writePlainByte(&out, b)

		case cfStateEsc:
			switch b {
			case '[':
				f.state = cfStateCSI
				f.seqBuf = append(f.seqBuf, b)
			case ']':
				f.state = cfStateOSC
				f.seqBuf = append(f.seqBuf, b)
			case '(', ')', '*', '+':
				// Character set designation (ESC ( <final>).
				f.state = cfStateEscCharset
				f.seqBuf = append(f.seqBuf, b)
			default:
				// Drop other 2-byte ESC sequences (e.g. DECSC/DECRC, RI, RIS)
				// so ConPTY initialization cannot disturb the host terminal.
				f.resetSeq()
			}

		case cfStateEscCharset:
			// Consume the final designation byte and drop the sequence.
			f.resetSeq()

		case cfStateCSI:
			f.seqBuf = append(f.seqBuf, b)
			if b >= 0x40 && b <= 0x7e {
				f.handleCSI(&out, f.seqBuf)
				f.resetSeq()
			} else if len(f.seqBuf) >= maxConPTYSeqBytes {
				f.resetSeq()
			}

		case cfStateOSC:
			switch b {
			case 0x07:
				f.seqBuf = append(f.seqBuf, b)
				f.handleOSC(&out, f.seqBuf)
				f.resetSeq()
			case 0x1b:
				f.state = cfStateOSCEsc
				f.seqBuf = append(f.seqBuf, b)
			default:
				f.seqBuf = append(f.seqBuf, b)
				if len(f.seqBuf) >= maxConPTYSeqBytes {
					f.resetSeq()
				}
			}

		case cfStateOSCEsc:
			switch b {
			case '\\', 0x07:
				f.seqBuf = append(f.seqBuf, b)
				f.handleOSC(&out, f.seqBuf)
				f.resetSeq()
			default:
				// False alarm: ESC inside OSC not followed by '\'.
				f.state = cfStateOSC
				f.seqBuf = append(f.seqBuf, b)
				if len(f.seqBuf) >= maxConPTYSeqBytes {
					f.resetSeq()
				}
			}
		}
	}

	if out.Len() == 0 {
		return nil
	}
	return out.Bytes()
}

// Flush discards any incomplete trailing escape sequence at stream EOF.
func (f *conptyOutputFilter) Flush() []byte {
	f.resetSeq()
	return nil
}

func (f *conptyOutputFilter) resetSeq() {
	f.state = cfStateNormal
	f.seqBuf = f.seqBuf[:0]
}

func (f *conptyOutputFilter) writePlainByte(out *bytes.Buffer, b byte) {
	switch b {
	case '\n':
		out.WriteByte('\n')
		f.hasOutput = true
		f.lastRow++
		f.curCol = 1
	case '\r':
		out.WriteByte('\r')
		f.curCol = 1
	default:
		out.WriteByte(b)
		if (b >= 0x20 && b != 0x7f) || b == '\t' {
			f.hasOutput = true
			// Count UTF-8 leading bytes (not continuation bytes 10xxxxxx) as columns.
			if (b & 0xc0) != 0x80 {
				f.curCol++
			}
		}
	}
}

func (f *conptyOutputFilter) handleCSI(out *bytes.Buffer, seq []byte) {
	if len(seq) < 3 {
		return
	}
	final := seq[len(seq)-1]
	params := string(seq[2 : len(seq)-1])

	// Preserve SGR color/style attributes unconditionally.
	if final == 'm' {
		out.Write(seq)
		return
	}

	// Drop private-mode CSI sequences (e.g. ?25l, ?25h, ?1049h, ?9001h) so
	// ConPTY cannot toggle cursor visibility or alternate screen buffers.
	if strings.HasPrefix(params, "?") || strings.HasPrefix(params, ">") || strings.HasPrefix(params, "<") || strings.HasPrefix(params, "=") {
		return
	}

	switch final {
	case 'n':
		// Cursor Position Report query (ESC[6n): answer ConPTY if requested
		// without leaking the query to the host terminal.
		if params == "6" && f.onDSR != nil {
			f.onDSR()
		}

	case 'H', 'f':
		row, col := parseCSI2Params(params, 1, 1)
		if !f.hasOutput {
			// Initial cursor positioning emitted by ConPTY startup frame.
			f.lastRow = row
			f.curCol = col
			return
		}
		switch {
		case row > f.lastRow:
			newlines := min(row-f.lastRow, maxConPTYNewlineCount)
			for i := 0; i < newlines; i++ {
				out.WriteString("\r\n")
			}
			f.lastRow = row
			f.curCol = 1
			if col > 1 {
				spaces := min(col-1, maxConPTYSpaceExpand)
				writeSpaces(out, spaces)
				f.curCol = 1 + spaces
			}
		case row == f.lastRow:
			if col <= 1 {
				out.WriteByte('\r')
				f.curCol = 1
			} else if col > f.curCol {
				spaces := min(col-f.curCol, maxConPTYSpaceExpand)
				writeSpaces(out, spaces)
				f.curCol += spaces
			}
		default:
			// ConPTY jumped to an earlier virtual row (e.g. repaint or buffer wrap).
			// Never move cursor upward into scrollback; start a clean line when needed.
			if col <= 1 && f.curCol > 1 {
				out.WriteString("\r\n")
				f.curCol = 1
			}
			f.lastRow = row
		}

	case 'C':
		// ConPTY often compresses runs of spaces into ESC[<n>C (Cursor Forward).
		spaces := min(parseCSI1Param(params, 1), maxConPTYSpaceExpand)
		writeSpaces(out, spaces)
		f.hasOutput = true
		f.curCol += spaces

	case 'G':
		col := parseCSI1Param(params, 1)
		if col <= 1 {
			out.WriteByte('\r')
			f.curCol = 1
		} else if col > f.curCol {
			spaces := min(col-f.curCol, maxConPTYSpaceExpand)
			writeSpaces(out, spaces)
			f.curCol += spaces
		}

	case 'B', 'E':
		newlines := min(parseCSI1Param(params, 1), maxConPTYNewlineCount)
		for i := 0; i < newlines; i++ {
			out.WriteString("\r\n")
		}
		f.hasOutput = true
		f.lastRow += newlines
		f.curCol = 1
	}
	// All other CSI sequences (J, K, A, D, F, c, r, s, u, etc.) are dropped.
}

func (f *conptyOutputFilter) handleOSC(out *bytes.Buffer, seq []byte) {
	// Keep OSC 8 hyperlinks; drop window title (OSC 0/2) and other ConPTY internal OSCs.
	if len(seq) >= 4 && bytes.HasPrefix(seq[2:], []byte("8;")) {
		out.Write(seq)
	}
}

func parseCSI1Param(params string, def int) int {
	if params == "" {
		return def
	}
	if idx := strings.IndexByte(params, ';'); idx >= 0 {
		params = params[:idx]
	}
	n, err := strconv.Atoi(params)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func parseCSI2Params(params string, def1, def2 int) (int, int) {
	if params == "" {
		return def1, def2
	}
	parts := strings.SplitN(params, ";", 2)
	p1 := def1
	if parts[0] != "" {
		if n, err := strconv.Atoi(parts[0]); err == nil && n > 0 {
			p1 = n
		}
	}
	p2 := def2
	if len(parts) == 2 && parts[1] != "" {
		second := parts[1]
		if idx := strings.IndexByte(second, ';'); idx >= 0 {
			second = second[:idx]
		}
		if n, err := strconv.Atoi(second); err == nil && n > 0 {
			p2 = n
		}
	}
	return p1, p2
}

func writeSpaces(out *bytes.Buffer, count int) {
	for i := 0; i < count; i++ {
		out.WriteByte(' ')
	}
}
