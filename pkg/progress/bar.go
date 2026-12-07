package progress

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

// DefaultFrames is the braille spinner used when Spin is set and Frames is empty.
var DefaultFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// BarOptions is the initial state of a Bar.
// Spin draws a spinner. A positive Total draws a progress track.
// With neither, the line is a settled count.
type BarOptions struct {
	Label     string
	Value     int64
	Total     int64
	Spin      bool
	DoneFrame string
	Frames    []string
	Print     func(string) string
}

// Bar renders one status line.
type Bar struct {
	sync.Mutex
	Value     atomic.Int64
	Label     string
	Total     int64
	Spin      bool
	DoneFrame string
	Frames    []string
	Print     func(string) string
	prefix    int
	track     int
	suffix    int
	i         int
}

// Render returns one line fitted to width.
// done replaces the spinner with DoneFrame.
func (b *Bar) Render(width int, done bool) string {
	if b == nil || width <= 0 {
		return ""
	}
	show := max(b.Value.Load(), 0)
	b.Lock()
	var text string
	switch {
	case b.Spin:
		text = b.spin(show, done)
	case b.Total > 0:
		if show > b.Total {
			show = b.Total
		}
		if b.prefix > 0 || b.track > 0 || b.suffix > 0 {
			text = b.aligned(show)
		} else {
			text = b.solo(width, show)
		}
	default:
		text = b.spin(show, true)
	}
	paint := b.Print
	b.Unlock()
	text = fit(text, width)
	if paint != nil {
		text = paint(text)
	}
	return text
}

func (b *Bar) spin(show int64, done bool) string {
	frames := b.Frames
	if len(frames) == 0 {
		frames = DefaultFrames
	}
	mark := b.DoneFrame
	if !done {
		mark = frames[b.i%len(frames)]
		b.i++
	}
	buf := new(strings.Builder)
	buf.WriteString(mark)
	if b.Label != "" {
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(b.Label)
	}
	if buf.Len() == 0 {
		return fmt.Sprintf("%d", show)
	}
	fmt.Fprintf(buf, " %d", show)
	return buf.String()
}

func formatStatus(value, total int64) string {
	pct := int(float64(value) * 100 / float64(total))
	return fmt.Sprintf("%3d%% (%d/%d)", pct, value, total)
}

func (b *Bar) aligned(show int64) string {
	buf := new(strings.Builder)
	if b.prefix > 0 {
		buf.WriteString(padRight(b.Label, b.prefix))
	}
	if b.track > 0 {
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(blocks(b.track, show, b.Total))
	}
	if b.suffix > 0 {
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(formatStatus(show, b.Total))
	}
	return buf.String()
}

func (b *Bar) solo(width int, show int64) string {
	status := formatStatus(show, b.Total)
	statusW := displayWidth(status)
	if statusW >= width {
		return status
	}
	label := b.Label
	barW := width - displayWidth(label) - statusW - 2
	if barW < 1 {
		return fit(label, width-statusW-1) + " " + status
	}
	return label + " " + blocks(barW, show, b.Total) + " " + status
}

func blocks(width int, cur, total int64) string {
	if width <= 0 {
		return ""
	}
	filled := 0
	if total > 0 && cur > 0 {
		filled = min(max(int(float64(cur)/float64(total)*float64(width)), 1), width)
	}
	return repeat("█", filled) + repeat("░", width-filled)
}
