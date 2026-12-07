package progress

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

const defaultInterval = 40 * time.Millisecond

type Options struct {
	Writer   io.Writer
	Interval time.Duration
	WidthOf  func() int
}

type Progress struct {
	Writer   io.Writer
	Interval time.Duration
	WidthOf  func() int

	slots    []*Bar
	cur      int
	rows     int
	lastTerm int

	mu      sync.Mutex
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	started bool
	stopped bool
	final   bool
}

// New starts a container that draws onto out.
func New(opts Options) *Progress {
	if opts.Writer == nil {
		return nil
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	return &Progress{
		Writer:   opts.Writer,
		Interval: interval,
		WidthOf:  opts.WidthOf,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

func Start(opts Options, bars ...*Bar) *Progress {
	p := New(opts)
	p.Set(bars...)
	p.Start()
	return p
}

func (p *Progress) Start() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.started || p.stopped {
		p.mu.Unlock()
		return
	}
	p.started = true
	p.mu.Unlock()
	go p.loop()
}

func (p *Progress) Set(bars ...*Bar) {
	if p == nil || len(bars) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	p.slots = make([]*Bar, 0, len(bars))
	for _, bar := range bars {
		if bar == nil {
			continue
		}
		p.slots = append(p.slots, bar)
	}
	p.renderLocked()
}

func (p *Progress) Close() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		p.mu.Lock()
		started := p.started
		p.stopped = true
		p.mu.Unlock()
		if started {
			close(p.stop)
			<-p.done
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.final = true
		p.renderLocked()
		if p.rows > 0 {
			fmt.Fprint(p.Writer, "\n")
		}
	})
}

func (p *Progress) loop() {
	defer close(p.done)
	ticker := time.NewTicker(p.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.mu.Lock()
			p.renderLocked()
			p.mu.Unlock()
		}
	}
}

// renderLocked redraws every row in one write. The caller must hold p.mu.
func (p *Progress) renderLocked() {
	if p.stopped && !p.final {
		return
	}
	term := max(p.termWidth(), 2)
	usable := term - 1
	prefix, track, suffix := barColumns(usable, p.slots)
	n := 0
	for _, s := range p.slots {
		s.Lock()
		s.prefix, s.track, s.suffix = prefix, track, suffix
		s.Unlock()
		n++
	}

	bb := new(bytes.Buffer)
	if p.cur > 0 {
		fmt.Fprintf(bb, "\x1b[%dA", p.cur)
	}

	resized := p.lastTerm != 0 && p.lastTerm != term
	old := p.rows
	if resized && old > 0 {
		bb.WriteString("\x1b[J")
	}
	limit := max(old, n)
	i := 0
	for _, s := range p.slots {
		if i > 0 {
			bb.WriteByte('\n')
		}
		text := fit(s.Render(usable, p.final), usable)
		bb.WriteByte('\r')
		bb.WriteString(text)
		bb.WriteString("\x1b[0K")
		i++
	}
	for ; i < limit; i++ {
		if i > 0 {
			bb.WriteByte('\n')
		}
		bb.WriteString("\r\x1b[2K")
	}
	if n == 0 {
		p.cur = 0
	} else {
		p.cur = n - 1
		if limit > n {
			fmt.Fprintf(bb, "\x1b[%dA", limit-n)
		}
	}
	p.rows = n
	p.lastTerm = term
	if bb.Len() == 0 {
		return
	}
	_, _ = p.Writer.Write(bb.Bytes())
}

func barColumns(usable int, slots []*Bar) (prefix, track, suffix int) {
	maxLabel, maxStatus := 0, 0
	n := 0
	for _, b := range slots {
		value := b.Value.Load()
		b.Lock()
		label := b.Label
		total := b.Total
		spin := b.Spin
		b.Unlock()
		if spin || total <= 0 {
			continue
		}
		n++
		if w := displayWidth(label); w > maxLabel {
			maxLabel = w
		}
		show := min(max(value, 0), total)
		if w := displayWidth(formatStatus(show, total)); w > maxStatus {
			maxStatus = w
		}
	}
	if n == 0 || usable <= 0 {
		return 0, 0, 0
	}
	const gap = 2
	track = usable - maxLabel - maxStatus - gap
	for track < 1 && maxLabel > 0 {
		maxLabel--
		track = usable - maxLabel - maxStatus - gap
	}
	for track < 1 && maxStatus > 0 {
		maxStatus--
		track = usable - maxLabel - maxStatus - gap
	}
	if track < 1 {
		track = 0
	}
	return maxLabel, track, maxStatus
}

func (p *Progress) termWidth() int {
	if p.WidthOf != nil {
		if w := p.WidthOf(); w > 0 {
			return w
		}
	}
	f, ok := p.Writer.(*os.File)
	if ok {
		w, _, err := term.GetSize(int(f.Fd()))
		if err == nil && w > 0 {
			return w
		}
	}
	if p.lastTerm > 0 {
		return p.lastTerm
	}
	return 80
}
