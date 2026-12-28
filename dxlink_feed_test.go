package tastytrade

import (
	"context"
	"testing"
	"time"
)

func TestCandleCollector_completesWithinRange(t *testing.T) {
	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	collector := newCandleCollector("/ESM26:XCME{=5m}", start, end)

	collector.observe(Candle{
		Symbol:    "/ESM26:XCME{=5m}",
		Timestamp: start,
		Open:      1,
	})
	collector.observe(Candle{
		Symbol:    "/ESM26:XCME{=5m}",
		Timestamp: end,
		Open:      2,
	})

	for i := 0; i < 3; i++ {
		collector.observe(Candle{
			Symbol:    "/ESM26:XCME{=5m}",
			Timestamp: end,
			Open:      2,
		})
	}

	select {
	case <-collector.done:
	case <-time.After(time.Second):
		t.Fatal("collector did not finish")
	}

	got := collector.result()
	if len(got) != 2 {
		t.Fatalf("expected 2 candles, got %d", len(got))
	}
}

func TestCandleCollector_ignoresOtherSymbols(t *testing.T) {
	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	collector := newCandleCollector("/ESM26:XCME{=5m}", start, end)

	collector.observe(Candle{
		Symbol:    "/NQM26:XCME{=5m}",
		Timestamp: start,
		Open:      1,
	})
	if len(collector.byTime) != 0 {
		t.Fatal("expected unrelated symbol to be ignored")
	}
}

func TestCandleCollector_singleBarAtStart(t *testing.T) {
	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	collector := newCandleCollector("/ESM26:XCME{=5m}", start, end)
	collector.observe(Candle{
		Symbol:    "/ESM26:XCME{=5m}",
		Timestamp: start,
		Open:      1,
	})
	if len(collector.byTime) != 1 {
		t.Fatalf("expected one stored candle, got %d", len(collector.byTime))
	}
}

func TestDXLinkFeed_dispatchFeedData_routesToHandler(t *testing.T) {
	f := NewDXLinkFeed(nil)

	var handled []Candle
	f.mu.Lock()
	f.handler = func(c Candle) { handled = append(handled, c) }
	f.mu.Unlock()

	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	f.dispatchFeedData(map[string]interface{}{
		"type": "FEED_DATA",
		"data": []interface{}{
			"Candle",
			[]interface{}{
				"/ESM26:XCME{=5m}", start.UnixMilli(), 1.0, 1.0, 1.0, 1.0, int64(10),
			},
		},
	})

	if len(handled) != 1 {
		t.Fatalf("expected handler to receive candle, got %d", len(handled))
	}
}

func TestDXLinkFeed_dispatchFeedData_routesToActiveFetch(t *testing.T) {
	f := NewDXLinkFeed(nil)
	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	collector := newCandleCollector("/ESM26:XCME{=5m}", start, end)

	f.fetchMu.Lock()
	f.activeFetch = collector
	f.fetchMu.Unlock()

	f.dispatchFeedData(map[string]interface{}{
		"type": "FEED_DATA",
		"data": []interface{}{
			"Candle",
			[]interface{}{
				"/ESM26:XCME{=5m}", start.UnixMilli(), 1.0, 1.0, 1.0, 1.0, int64(10),
			},
		},
	})

	if len(collector.byTime) != 1 {
		t.Fatalf("expected collector to receive candle, got %d", len(collector.byTime))
	}
}

func TestDXLinkFeed_invalidateSession(t *testing.T) {
	f := NewDXLinkFeed(nil)
	f.setConnected(true)
	f.invalidateSession()
	if f.Connected() {
		t.Fatal("expected disconnected after invalidate")
	}
}

func TestDXLinkFeed_FetchHistorical_liveFailureInvalidatesAndOneShots(t *testing.T) {
	api := NewTastytradeAPI("http://example.invalid")
	f := NewDXLinkFeed(api)
	f.setConnected(true)

	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	_, err := f.FetchHistorical(context.Background(), "/ESM26:XCME", "5m", start, end)
	if err == nil {
		t.Fatal("expected one-shot fallback to fail without auth")
	}
	if f.Connected() {
		t.Fatal("live fetch failure should invalidate session for reconnect")
	}
}

func TestDXLinkFeed_FetchHistorical_notConnectedUsesOneShot(t *testing.T) {
	api := NewTastytradeAPI("http://example.invalid")
	f := NewDXLinkFeed(api)
	if f.Connected() {
		t.Fatal("expected disconnected feed")
	}

	start := time.Date(2026, 6, 24, 14, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 24, 15, 0, 0, 0, time.UTC)
	_, err := f.FetchHistorical(context.Background(), "/ESM26:XCME", "5m", start, end)
	if err == nil {
		t.Fatal("expected one-shot fetch to fail without auth")
	}
}

func TestDXLinkFeed_Healthy_whenDisconnected(t *testing.T) {
	f := NewDXLinkFeed(nil)
	if f.Healthy(time.Minute) {
		t.Fatal("disconnected feed should not be healthy")
	}
}
