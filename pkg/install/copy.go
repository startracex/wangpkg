package install

import (
	"path/filepath"
	"sync"
)

type copyLanes struct {
	mu    sync.Mutex
	lanes map[string]*copyLane
}

type copyLane struct {
	mu sync.Mutex
	n  int
}

func (c *copyLanes) do(src string, fn func() error) error {
	key := filepath.Clean(src)

	c.mu.Lock()
	if c.lanes == nil {
		c.lanes = make(map[string]*copyLane)
	}
	lane, ok := c.lanes[key]
	if !ok {
		lane = &copyLane{}
		c.lanes[key] = lane
	}
	lane.n++
	c.mu.Unlock()

	lane.mu.Lock()
	err := fn()
	lane.mu.Unlock()

	c.mu.Lock()
	lane.n--
	if lane.n == 0 {
		delete(c.lanes, key)
	}
	c.mu.Unlock()
	return err
}
