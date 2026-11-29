package service

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

// WorkDrain closes admission before waiting, so a new handler or task cannot
// race a zero-work observation during graceful shutdown. It also counts HTTP
// handlers whose connections were hijacked and are ignored by Server.Shutdown.
type WorkDrain struct {
	mu       sync.Mutex
	active   int
	stopping chan struct{}
	drained  chan struct{}
}

func NewWorkDrain() *WorkDrain {
	return &WorkDrain{stopping: make(chan struct{}), drained: make(chan struct{})}
}

func (drain *WorkDrain) Begin() bool {
	drain.mu.Lock()
	defer drain.mu.Unlock()
	select {
	case <-drain.stopping:
		return false
	default:
		drain.active++
		return true
	}
}

func (drain *WorkDrain) Done() {
	drain.mu.Lock()
	defer drain.mu.Unlock()
	drain.active--
	if drain.active < 0 {
		panic("work drain completed without admission")
	}
	select {
	case <-drain.stopping:
		if drain.active == 0 {
			close(drain.drained)
		}
	default:
	}
}

func (drain *WorkDrain) Stop() {
	drain.mu.Lock()
	defer drain.mu.Unlock()
	select {
	case <-drain.stopping:
		return
	default:
		close(drain.stopping)
		if drain.active == 0 {
			close(drain.drained)
		}
	}
}

func (drain *WorkDrain) Wait(ctx context.Context) error {
	select {
	case <-drain.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (drain *WorkDrain) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !drain.Begin() {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		defer drain.Done()
		c.Next()
	}
}
