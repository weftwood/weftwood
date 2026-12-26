package ratelimit

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func take(t *testing.T, l Limiter, key string, want time.Duration) {
	t.Helper()
	if wait, err := l.Take(context.Background(), key); wait != want || err != nil {
		t.Fatalf("Take(%q) = %v, %v; want %v", key, wait, err, want)
	}
}

func TestMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := Memory(2, time.Minute)
		take(t, l, "a", 0)
		time.Sleep(20 * time.Second)
		take(t, l, "a", 0)
		take(t, l, "a", 40*time.Second)
		take(t, l, "b", 0)

		// Refused events do not extend the window.
		time.Sleep(39 * time.Second)
		take(t, l, "a", time.Second)
		time.Sleep(time.Second)
		take(t, l, "a", 0)

		take(t, l, "a", 0)
		take(t, l, "a", time.Minute)
		if err := l.Reset(t.Context(), "a"); err != nil {
			t.Fatal(err)
		}
		take(t, l, "a", 0)
		if err := l.Reset(t.Context(), "unknown"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMemoryAtOnce(t *testing.T) {
	l := Memory(5, time.Hour)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if wait, _ := l.Take(t.Context(), "a"); wait == 0 {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 5 {
		t.Fatalf("%d of 200 events allowed, want 5", n)
	}
}

func TestMemoryIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := Memory(1, time.Minute).(*memory)
		take(t, m, "first", 0)
		time.Sleep(time.Second)
		take(t, m, "second", 0)
		for i := range maxEntries - 1 {
			take(t, m, fmt.Sprint(i), 0)
		}
		if len(m.entries) != maxEntries || m.order.Len() != maxEntries {
			t.Fatalf("%d entries, %d ordered; want %d", len(m.entries), m.order.Len(), maxEntries)
		}
		// Only the key whose window ends first was dropped.
		take(t, m, "second", time.Minute)
		time.Sleep(time.Minute)
		take(t, m, "new", 0)
		if len(m.entries) != 1 || m.order.Len() != 1 {
			t.Fatalf("%d entries, %d ordered after the windows ended; want 1", len(m.entries), m.order.Len())
		}
	})
}

func TestInvalid(t *testing.T) {
	for name, fn := range map[string]func(){
		"no events": func() { Memory(0, time.Minute) },
		"no window": func() { new(Store).Limiter("a", 1, 0) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
	if _, err := New(nil, Postgres); err == nil {
		t.Error("New accepted a nil database")
	}
}

func TestKeysAreHashed(t *testing.T) {
	a := &shared{name: "login"}
	if k := a.key("ann@example.com"); len(k) != 64 || strings.Contains(k, "ann") {
		t.Errorf("key = %q", k)
	}
	if b := (&shared{name: "email"}); a.key("x") == b.key("x") {
		t.Error("limiters with different names share a key")
	}
}
