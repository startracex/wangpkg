package progress

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// fit returns s truncated to at most width cells.
// ANSI sequences take no cells. A truncated colored string is reset.
func fit(s string, width int) string {
	if width <= 0 || s == "" {
		return ""
	}
	b := new(strings.Builder)
	cells := 0
	truncated := false
	colored := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			n := skipANSI(s[i:])
			if n > 0 {
				b.WriteString(s[i : i+n])
				colored = true
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w := runeWidth(r)
		if cells+w > width {
			truncated = true
			break
		}
		b.WriteRune(r)
		cells += w
		i += size
	}
	if truncated && colored {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

func displayWidth(s string) int {
	cells := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if n := skipANSI(s[i:]); n > 0 {
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		cells += runeWidth(r)
		i += size
	}
	return cells
}

func skipANSI(s string) int {
	if len(s) < 2 || s[0] != 0x1b {
		return 0
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7E {
				return i + 1
			}
		}
		return len(s)
	case ']':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	default:
		return 2
	}
}

func runeWidth(r rune) int {
	if r < 0x20 || r == 0x7f {
		return 0
	}
	if r < 0x7f {
		return 1
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
		return 0
	}
	if isWide(r) {
		return 2
	}
	return 1
}

func isWide(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F:
		return true
	case r >= 0x2E80 && r <= 0xA4CF && !(r >= 0x2500 && r <= 0x259F):
		return true
	case r >= 0xAC00 && r <= 0xD7A3:
		return true
	case r >= 0xF900 && r <= 0xFAFF:
		return true
	case r >= 0xFE10 && r <= 0xFE19:
		return true
	case r >= 0xFE30 && r <= 0xFE6F:
		return true
	case r >= 0xFF01 && r <= 0xFF60:
		return true
	case r >= 0xFFE0 && r <= 0xFFE6:
		return true
	case r >= 0x1F300 && r <= 0x1FAFF:
		return true
	case r >= 0x20000 && r <= 0x3FFFD:
		return true
	default:
		return false
	}
}

func repeat(s string, n int) string {
	return strings.Repeat(s, max(n, 0))
}

func padRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := displayWidth(s)
	if w >= width {
		return fit(s, width)
	}
	return s + strings.Repeat(" ", width-w)
}
