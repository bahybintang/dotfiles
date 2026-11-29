package namer

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Backoff delays after a model provider fails: 5 min, doubling to 1 h.
const (
	BackoffMin = 5 * time.Minute
	BackoffMax = time.Hour
)

// Backoff is the state file of one provider: "<until-unix> <delay-seconds>".
type Backoff struct{ Path string }

func (b Backoff) read() (until time.Time, delay time.Duration) {
	raw, err := os.ReadFile(b.Path)
	if err != nil {
		return
	}
	f := strings.Fields(string(raw))
	if len(f) != 2 {
		return
	}
	u, _ := strconv.ParseInt(f[0], 10, 64)
	d, _ := strconv.ParseInt(f[1], 10, 64)
	return time.Unix(u, 0), time.Duration(d) * time.Second
}

// Active reports whether the provider should be skipped at now.
func (b Backoff) Active(now time.Time) bool {
	until, _ := b.read()
	return now.Before(until)
}

// Fail records a failure and returns the new delay.
func (b Backoff) Fail(now time.Time) time.Duration {
	until, d := b.read()
	if now.Sub(until) > BackoffMax {
		d = 0 // the last failure is long past: start over
	}
	if d < BackoffMin {
		d = BackoffMin
	} else if d *= 2; d > BackoffMax {
		d = BackoffMax
	}
	WriteFile(b.Path, []byte(fmt.Sprintf("%d %d\n", now.Add(d).Unix(), int64(d/time.Second))))
	return d
}

// Reset clears the state after a success.
func (b Backoff) Reset() { os.Remove(b.Path) }
