package web

import (
	"sync"
	"time"
)

// limiter conta ações por chave em janelas fixas. Fica na memória: um deploy zera a conta.
type limiter struct {
	mu   sync.Mutex
	seen map[string]window
}

type window struct {
	ends time.Time
	n    int
}

// allow soma uma ação e diz se ela ainda cabe no limite.
func (l *limiter) allow(key string, limit int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.seen) > 10_000 {
		for k, w := range l.seen {
			if now.After(w.ends) {
				delete(l.seen, k)
			}
		}
	}
	w := l.seen[key]
	if now.After(w.ends) {
		w = window{ends: now.Add(per)}
	}
	w.n++
	if l.seen == nil {
		l.seen = map[string]window{}
	}
	l.seen[key] = w
	return w.n <= limit
}
