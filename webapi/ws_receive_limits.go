package webapi

import (
	"sync"
	"time"
	"unicode/utf8"
)

// Each frame spends a token, including control and empty data frames.
// Allow bursts, but bound sustained work across sockets and pages.
type wsWork struct {
	at     time.Time
	tokens float64
}

func (b *wsWork) take(now time.Time, limit float64) bool {
	if b.at.IsZero() {
		b.tokens = limit
	} else {
		b.tokens = min(limit, b.tokens+now.Sub(b.at).Seconds()*limit)
	}
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

var wsReceiveProcess struct {
	sync.Mutex
	work wsWork
}

func (c *wsConn) receiveWork(local *wsWork) bool {
	now := time.Now()
	if !local.take(now, 1024) {
		return false
	}
	c.nb.mu.Lock()
	ok := c.nb.wsWork.take(now, 4096)
	c.nb.mu.Unlock()
	if !ok {
		return false
	}
	wsReceiveProcess.Lock()
	ok = wsReceiveProcess.work.take(now, 16384)
	wsReceiveProcess.Unlock()
	return ok
}

func wsValidClose(code int, reason []byte) bool {
	return utf8.Valid(reason) && (code >= 3000 && code <= 4999 ||
		code >= 1000 && code <= 1014 && code != 1004 && code != 1005 && code != 1006)
}
