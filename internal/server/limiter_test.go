package server

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestLimiterBurstAndRefill(t *testing.T) {
	l := newLimiter(10, 10) // 10 a minute: one every 6 seconds
	for i := range 10 {
		if ok, _ := l.allow("a", t0); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	if ok, retry := l.allow("a", t0); ok || retry != 6 {
		t.Fatalf("11th attempt: %v, retry %d; want refused, retry 6", ok, retry)
	}
	if ok, _ := l.allow("b", t0); !ok {
		t.Fatal("another key shares the bucket")
	}
	if ok, retry := l.allow("a", t0.Add(6*time.Second-time.Nanosecond)); ok || retry != 1 {
		t.Fatalf("just before the refill: %v, retry %d", ok, retry)
	}
	if ok, _ := l.allow("a", t0.Add(6*time.Second)); !ok {
		t.Fatal("refused after exactly one refill interval")
	}
	if ok, _ := l.allow("a", t0.Add(6*time.Second)); ok {
		t.Fatal("two attempts after one refill interval")
	}
	// A long pause refills the bucket to the burst, not beyond it.
	later := t0.Add(time.Hour)
	for i := range 10 {
		if ok, _ := l.allow("a", later); !ok {
			t.Fatalf("after a pause, attempt %d refused", i+1)
		}
	}
	if ok, _ := l.allow("a", later); ok {
		t.Fatal("a pause filled the bucket beyond its burst")
	}
}

func TestLimiterForgetsOnlyFullBuckets(t *testing.T) {
	l := newLimiter(10, 10)
	l.allow("idle", t0)
	for range 10 {
		l.allow("busy", t0.Add(55*time.Second))
	}
	// 61 seconds on: "idle" refilled after 6 s; "busy" is still short.
	l.allow("other", t0.Add(61*time.Second))
	if _, ok := l.buckets["idle"]; ok {
		t.Error("a full bucket was kept")
	}
	if _, ok := l.buckets["busy"]; !ok {
		t.Error("a bucket that isn't full was forgotten")
	}
	if ok, _ := l.allow("busy", t0.Add(61*time.Second)); !ok {
		t.Error("busy: one refill after 6 seconds was lost")
	}
	if ok, _ := l.allow("busy", t0.Add(61*time.Second)); ok {
		t.Error("busy: the bucket was refilled by forgetting it")
	}
}

func TestLimiterClockGoingBack(t *testing.T) {
	l := newLimiter(10, 1)
	l.allow("a", t0)
	// The bucket counts as just emptied, not as empty for an hour.
	if ok, retry := l.allow("a", t0.Add(-time.Hour)); ok || retry != 6 {
		t.Fatalf("clock an hour back: %v, retry %d; want refused, retry 6", ok, retry)
	}
	if ok, _ := l.allow("a", t0.Add(-time.Hour+6*time.Second)); !ok {
		t.Fatal("clock an hour back: refused after one interval")
	}
}
