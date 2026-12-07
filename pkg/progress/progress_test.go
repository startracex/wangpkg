package progress

import (
	"strings"
	"testing"
	"time"
)

func TestSpinnerAdvancesAndFits(t *testing.T) {
	s := &Bar{Label: "Resolved", Spin: true, Frames: []string{"1", "2"}}
	if got := s.Render(40, false); got != "1 Resolved 0" {
		t.Fatalf("first frame = %q", got)
	}
	s.Value.Store(3)
	if got := s.Render(40, false); got != "2 Resolved 3" {
		t.Fatalf("second frame = %q", got)
	}
	if got := s.Render(40, true); got != "Resolved 3" {
		t.Fatalf("final frame = %q", got)
	}
	s.Spin = false
	if got := s.Render(40, false); got != "Resolved 3" {
		t.Fatalf("settled frame = %q", got)
	}
}

func TestCloseUsesDoneMark(t *testing.T) {
	var fw frames
	p := Start(Options{Writer: &fw, Interval: time.Hour, WidthOf: func() int { return 40 }})
	s := &Bar{Label: "Resolved", Spin: true, Frames: []string{"*"}}
	s.Value.Store(4)
	p.Set(s)
	p.Close()

	var text string
	for _, frame := range fw.list {
		if strings.Contains(frame, "Resolved") {
			text = paintedText(frame)
		}
	}
	if text != "Resolved 4" {
		t.Fatalf("final frame = %q", text)
	}
}

func TestSpinnerFits(t *testing.T) {
	long := &Bar{Label: "Resolved the entire workspace", Spin: true}
	got := long.Render(8, false)
	if displayWidth(got) > 8 {
		t.Fatalf("width 8: %q is %d cells", got, displayWidth(got))
	}
}

func TestBarFitsWidth(t *testing.T) {
	b := &Bar{Label: "Downloading", Total: 100}
	b.Value.Store(40)
	for _, w := range []int{8, 16, 24, 40, 80} {
		got := b.Render(w, false)
		if displayWidth(got) > w {
			t.Errorf("width %d: %q is %d cells", w, got, displayWidth(got))
		}
		if w >= 24 && (!strings.Contains(got, "40%") || !strings.Contains(got, "40/100")) {
			t.Errorf("width %d lost the counts: %q", w, got)
		}
	}
	if displayWidth("█") != 1 || displayWidth("░") != 1 {
		t.Fatal("block glyphs must occupy one cell")
	}
}

func TestFitKeepsANSIWidth(t *testing.T) {
	got := fit("\x1b[32mhello\x1b[0m", 4)
	if displayWidth(got) != 4 {
		t.Fatalf("width = %d (%q)", displayWidth(got), got)
	}
	if !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatalf("truncated color was not reset: %q", got)
	}
}

func TestContainerStacksAndSwaps(t *testing.T) {
	var fw frames
	p := Start(Options{Writer: &fw, Interval: time.Hour, WidthOf: func() int { return 60 }})
	defer p.Close()

	spin := &Bar{Label: "Resolved", Spin: true, Frames: []string{"*"}}
	bar := &Bar{Label: "Downloading", Total: 100}
	bar.Value.Store(25)
	p.Set(spin, bar)
	frame := fw.last()
	if !strings.Contains(frame, "Resolved") || !strings.Contains(frame, "Downloading") || !strings.Contains(frame, "\n") {
		t.Fatalf("stacked frame = %q", frame)
	}

	extract := &Bar{Label: "Extracting", Total: 10}
	extract.Value.Store(4)
	p.Set(bar, extract)
	frame = fw.last()
	if strings.Contains(paintedText(frame), "Resolved") {
		t.Fatalf("old spinner still visible: %q", frame)
	}
	if !strings.Contains(frame, "Downloading") || !strings.Contains(frame, "Extracting") {
		t.Fatalf("swapped frame = %q", frame)
	}

	p.Set(extract)
	frame = fw.last()
	if strings.Contains(paintedText(frame), "Downloading") {
		t.Fatalf("removed bar still visible: %q", frame)
	}
	if !strings.Contains(frame, "\x1b[2K") {
		t.Fatalf("dropping a row did not clear the stale line: %q", frame)
	}
}

func TestBarsAlign(t *testing.T) {
	var fw frames
	p := Start(Options{Writer: &fw, Interval: time.Hour, WidthOf: func() int { return 60 }})
	defer p.Close()

	download := &Bar{Label: "Downloading", Total: 100}
	download.Value.Store(100)
	extract := &Bar{Label: "Extracting", Total: 80}
	extract.Value.Store(40)
	p.Set(download, extract)

	lines := paintedLines(fw.last())
	if len(lines) != 2 {
		t.Fatalf("lines = %#v", lines)
	}
	if trackStart(lines[0]) < 0 || trackStart(lines[0]) != trackStart(lines[1]) {
		t.Fatalf("tracks start at different columns:\n%s\n%s", lines[0], lines[1])
	}
	if trackLen(lines[0]) != trackLen(lines[1]) {
		t.Fatalf("tracks differ in length:\n%s\n%s", lines[0], lines[1])
	}
}

func TestResizeRepaintsToNewWidth(t *testing.T) {
	width := 48
	var fw frames
	p := Start(Options{
		Writer:   &fw,
		Interval: time.Hour,
		WidthOf:  func() int { return width },
	})
	defer p.Close()

	bar := &Bar{Label: "Downloading", Total: 100}
	bar.Value.Store(40)
	p.Set(bar)
	wide := paintedText(fw.last())
	if wide == "" {
		t.Fatal("missing wide frame")
	}

	width = 16
	p.mu.Lock()
	p.renderLocked()
	p.mu.Unlock()
	frame := fw.last()
	if !strings.Contains(frame, "\x1b[J") {
		t.Fatalf("resize did not clear the previous line: %q", frame)
	}
	narrow := paintedText(frame)
	if narrow == "" || displayWidth(narrow) > 15 {
		t.Fatalf("narrow line = %q (%d cells)", narrow, displayWidth(narrow))
	}
	if displayWidth(wide) <= displayWidth(narrow) {
		t.Fatalf("wide %q (%d) is not wider than narrow %q (%d)", wide, displayWidth(wide), narrow, displayWidth(narrow))
	}
}

type frames struct {
	list []string
}

func (f *frames) Write(p []byte) (int, error) {
	f.list = append(f.list, string(p))
	return len(p), nil
}

func (f *frames) last() string {
	if len(f.list) == 0 {
		return ""
	}
	return f.list[len(f.list)-1]
}

func paintedLines(frame string) []string {
	var lines []string
	for part := range strings.SplitSeq(frame, "\n") {
		if text := paintedText(part); text != "" {
			lines = append(lines, text)
		}
	}
	return lines
}

func trackStart(s string) int {
	w := 0
	for _, r := range s {
		if r == '█' || r == '░' {
			return w
		}
		w += runeWidth(r)
	}
	return -1
}

func trackLen(s string) int {
	n := 0
	for _, r := range s {
		if r == '█' || r == '░' {
			n++
		}
	}
	return n
}

func paintedText(frame string) string {
	b := new(strings.Builder)
	for part := range strings.SplitSeq(frame, "\r") {
		if i := strings.Index(part, "\x1b"); i >= 0 {
			part = part[:i]
		}
		b.WriteString(strings.ReplaceAll(part, "\n", ""))
	}
	return b.String()
}
