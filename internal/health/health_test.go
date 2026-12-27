package health

import (
	"testing"
	"time"
)

func TestSlowTickIsNotADeadLoop(t *testing.T) {
	start := time.Now()
	r := New()
	r.Register("chat", 2*time.Second, 10*time.Minute)
	r.Observe("chat", start)
	for after, want := range map[time.Duration]bool{8 * time.Minute: true, 11 * time.Minute: false} {
		r.now = func() time.Time { return start.Add(after) }
		if got := r.Snapshot().Healthy; got != want {
			t.Errorf("%s into a tick: healthy=%v, want %v", after, got, want)
		}
	}
}
