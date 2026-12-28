package tastytrade

import (
	"testing"
	"time"
)

// Regression: gap fetch from last cached bar (17:00) through session close (21:00)
// must not complete after the first few bars when no candle lands exactly on startMs.
func TestCandleCollector_gapFromLastBarThroughClose(t *testing.T) {
	start := time.Date(2026, 6, 26, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 26, 21, 0, 0, 0, time.UTC)
	collector := newCandleCollector("/ESM26:XCME{=5m}", start, end)

	// First returned bar is after start — previously triggered early exit at idleTicks>=50.
	for ts := start.Add(5 * time.Minute); !ts.After(end); ts = ts.Add(5 * time.Minute) {
		collector.observe(Candle{
			Symbol:    "/ESM26:XCME{=5m}",
			Timestamp: ts,
			Close:     7400,
		})
	}

	select {
	case <-collector.done:
	case <-time.After(time.Second):
		t.Fatal("collector did not finish after reaching session close")
	}

	got := collector.result()
	if len(got) != 48 {
		t.Fatalf("expected 48 five-minute bars, got %d", len(got))
	}
	if !got[len(got)-1].Timestamp.Equal(end) {
		t.Fatalf("last bar = %v want %v", got[len(got)-1].Timestamp, end)
	}
}

func TestCandlesReachedEnd(t *testing.T) {
	end := time.Date(2026, 6, 26, 21, 0, 0, 0, time.UTC)
	bar := (5 * time.Minute).Milliseconds()
	byTime := map[int64]Candle{
		time.Date(2026, 6, 26, 20, 55, 0, 0, time.UTC).UnixMilli(): {},
	}
	if !candlesReachedEnd(byTime, end.UnixMilli(), bar) {
		t.Fatal("20:55 bar should satisfy 21:00 close for 5m granularity")
	}
}
