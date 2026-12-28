package tastytrade

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

// DXLinkFeed keeps one authenticated DXLink websocket during market hours.
// A single read loop delivers live candles to onCandle and serves historical Fetch calls
// on the same connection (serialized via fetchMu).
type DXLinkFeed struct {
	api *TastytradeAPI

	mu      sync.RWMutex
	session *CandleSession
	handler CandleHandler

	fetchMu     sync.Mutex
	activeFetch *candleCollector

	stateMu       sync.RWMutex
	connected     bool
	lastCandleAt  time.Time
	lastConnectAt time.Time
}

func NewDXLinkFeed(api *TastytradeAPI) *DXLinkFeed {
	return &DXLinkFeed{api: api}
}

func (f *DXLinkFeed) Connected() bool {
	f.stateMu.RLock()
	defer f.stateMu.RUnlock()
	return f.connected
}

func (f *DXLinkFeed) Healthy(within time.Duration) bool {
	f.stateMu.RLock()
	defer f.stateMu.RUnlock()
	if !f.connected {
		return false
	}
	if f.lastCandleAt.IsZero() {
		return time.Since(f.lastConnectAt) < 2*time.Minute
	}
	return time.Since(f.lastCandleAt) <= within
}

func (f *DXLinkFeed) LastCandleAt() time.Time {
	f.stateMu.RLock()
	defer f.stateMu.RUnlock()
	return f.lastCandleAt
}

func (f *DXLinkFeed) setConnected(v bool) {
	f.stateMu.Lock()
	f.connected = v
	if v {
		f.lastConnectAt = time.Now()
	}
	f.stateMu.Unlock()
}

func (f *DXLinkFeed) markCandle() {
	f.stateMu.Lock()
	f.lastCandleAt = time.Now()
	f.stateMu.Unlock()
}

// RunSession dials DXLink, subscribes to live feeds, and reads until ctx is cancelled or the
// connection fails. Reconnect with backoff is handled by the caller.
func (f *DXLinkFeed) RunSession(ctx context.Context, subs []CandleSubscription, handler CandleHandler) error {
	if len(subs) == 0 {
		return fmt.Errorf("tastytrade dxlink feed: no subscriptions")
	}

	_ = f.api.RefreshOAuth2()
	tokens, err := f.api.GetQuoteTokens()
	if err != nil {
		return fmt.Errorf("quote tokens: %w", err)
	}

	f.mu.Lock()
	if f.session != nil {
		_ = f.session.Close()
	}
	session, err := OpenCandleSession(tokens.DXLinkURL, tokens.Token)
	if err != nil {
		f.mu.Unlock()
		return err
	}
	f.session = session
	f.handler = handler
	f.mu.Unlock()

	f.setConnected(true)
	defer func() {
		f.setConnected(false)
		f.mu.Lock()
		if f.session != nil {
			_ = f.session.Close()
			f.session = nil
		}
		f.handler = nil
		f.mu.Unlock()
	}()

	if err := f.subscribeLive(subs); err != nil {
		return err
	}

	return f.readLoop(ctx)
}

func (f *DXLinkFeed) subscribeLive(subs []CandleSubscription) error {
	add := make([]map[string]interface{}, 0, len(subs))
	for _, sub := range subs {
		fromTime := sub.FromTime
		if fromTime.IsZero() {
			fromTime = time.Now().Add(-6 * time.Hour)
		}
		add = append(add, map[string]interface{}{
			"type":     "Candle",
			"symbol":   fmt.Sprintf("%s{=%s}", sub.StreamerSymbol, sub.Interval),
			"fromTime": fromTime.UnixMilli(),
		})
	}
	return f.send(map[string]interface{}{
		"channel": candleFeedChannel,
		"type":    "FEED_SUBSCRIPTION",
		"add":     add,
	})
}

func (f *DXLinkFeed) send(payload map[string]interface{}) error {
	f.mu.Lock()
	session := f.session
	f.mu.Unlock()
	if session == nil || session.conn == nil {
		return fmt.Errorf("tastytrade dxlink feed: session closed")
	}
	return dxSend(session.conn, payload)
}

func (f *DXLinkFeed) readLoop(ctx context.Context) error {
	readDeadline := func() {
		f.mu.Lock()
		session := f.session
		f.mu.Unlock()
		if session != nil && session.conn != nil {
			_ = session.conn.SetDeadline(time.Now().Add(90 * time.Second))
		}
	}
	readDeadline()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		f.mu.Lock()
		session := f.session
		f.mu.Unlock()
		if session == nil || session.conn == nil {
			return fmt.Errorf("tastytrade dxlink feed: session closed")
		}

		msg, err := dxRecv(session.conn)
		if err != nil {
			return err
		}
		readDeadline()

		switch msg["type"] {
		case "FEED_DATA":
			f.dispatchFeedData(msg)
		case "KEEPALIVE":
			readDeadline()
			_ = dxSend(session.conn, map[string]interface{}{"type": "KEEPALIVE", "channel": 0})
		}
	}
}

func (f *DXLinkFeed) dispatchFeedData(msg map[string]interface{}) {
	dataRaw, ok := msg["data"].([]interface{})
	if !ok || len(dataRaw) < 2 {
		return
	}
	eventType, _ := dataRaw[0].(string)
	if eventType != "Candle" {
		return
	}
	fields, ok := dataRaw[1].([]interface{})
	if !ok {
		return
	}

	for len(fields) >= 7 {
		symbol, _ := fields[0].(string)
		ts := toInt64(fields[1])
		open := toFloat(fields[2])
		high := toFloat(fields[3])
		low := toFloat(fields[4])
		closePx := toFloat(fields[5])
		vol := toInt64(fields[6])
		fields = fields[7:]

		if ts == 0 || math.IsNaN(open) {
			continue
		}

		c := Candle{
			Symbol:    symbol,
			Timestamp: time.UnixMilli(ts).UTC(),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closePx,
			Volume:    vol,
		}

		f.markCandle()

		f.mu.RLock()
		handler := f.handler
		f.mu.RUnlock()
		if handler != nil {
			handler(c)
		}

		f.fetchMu.Lock()
		if f.activeFetch != nil {
			f.activeFetch.observe(c)
		}
		f.fetchMu.Unlock()
	}
}

// FetchHistorical returns candles for a symbol/interval/range. When the feed is connected,
// the request reuses the live websocket (serialized). On failure the live session is torn
// down so the manager reconnects, and the same request falls back to a one-shot session.
func (f *DXLinkFeed) FetchHistorical(ctx context.Context, symbol, interval string, start, end time.Time) ([]Candle, error) {
	if end.IsZero() {
		end = time.Now()
	}
	if start.After(end) {
		return nil, fmt.Errorf("tastytrade: start after end")
	}

	if f.Connected() {
		candles, err := f.fetchOnLiveSession(ctx, symbol, interval, start, end)
		if err == nil {
			return candles, nil
		}
		f.invalidateSession()
		return f.fetchOneShot(ctx, symbol, interval, start, end)
	}
	return f.fetchOneShot(ctx, symbol, interval, start, end)
}

// invalidateSession closes the live websocket so readLoop exits and the manager reconnects.
func (f *DXLinkFeed) invalidateSession() {
	f.mu.Lock()
	if f.session != nil {
		_ = f.session.Close()
		f.session = nil
	}
	f.mu.Unlock()
	f.setConnected(false)
}

func (f *DXLinkFeed) fetchOnLiveSession(ctx context.Context, symbol, interval string, start, end time.Time) ([]Candle, error) {
	f.fetchMu.Lock()
	if !f.Connected() {
		f.fetchMu.Unlock()
		return f.fetchOneShot(ctx, symbol, interval, start, end)
	}

	candleSymbol := fmt.Sprintf("%s{=%s}", symbol, interval)
	collector := newCandleCollector(candleSymbol, start, end)
	f.activeFetch = collector
	f.fetchMu.Unlock()

	defer func() {
		f.fetchMu.Lock()
		f.activeFetch = nil
		f.fetchMu.Unlock()
	}()

	if err := f.send(map[string]interface{}{
		"channel": candleFeedChannel,
		"type":    "FEED_SUBSCRIPTION",
		"add": []map[string]interface{}{
			{
				"type":     "Candle",
				"symbol":   candleSymbol,
				"fromTime": start.UnixMilli(),
			},
		},
	}); err != nil {
		return nil, err
	}

	deadline := time.Now().Add(candleFetchDeadline(start, end))
	for {
		select {
		case <-ctx.Done():
			return collector.result(), ctx.Err()
		case <-collector.done:
			return collector.result(), collector.err
		case <-time.After(time.Until(deadline)):
			if collector.count() > 0 {
				return collector.result(), nil
			}
			return nil, fmt.Errorf("tastytrade: fetch timed out for %s", candleSymbol)
		}
	}
}

func (f *DXLinkFeed) fetchOneShot(ctx context.Context, symbol, interval string, start, end time.Time) ([]Candle, error) {
	_ = f.api.RefreshOAuth2()
	tokens, err := f.api.GetQuoteTokens()
	if err != nil {
		return nil, fmt.Errorf("quote tokens: %w", err)
	}
	return FetchCandles(ctx, tokens.DXLinkURL, tokens.Token, symbol, interval, start, end)
}

type candleCollector struct {
	candleSymbol string
	startMs      int64
	endMs        int64
	barPeriodMs  int64

	mu        sync.Mutex
	byTime    map[int64]Candle
	done      chan struct{}
	err       error
	idleTicks int
}

func newCandleCollector(candleSymbol string, start, end time.Time) *candleCollector {
	barPeriod := candleBarPeriod(candleSymbol)
	return &candleCollector{
		candleSymbol: candleSymbol,
		startMs:      start.UnixMilli(),
		endMs:        end.UnixMilli(),
		barPeriodMs:  barPeriod.Milliseconds(),
		byTime:       make(map[int64]Candle),
		done:         make(chan struct{}),
	}
}

func (c *candleCollector) observe(candle Candle) {
	if candle.Symbol != c.candleSymbol {
		return
	}
	ts := candle.Timestamp.UnixMilli()

	c.mu.Lock()
	defer c.mu.Unlock()

	if ts < c.startMs || ts > c.endMs {
		return
	}
	if _, exists := c.byTime[ts]; !exists {
		c.idleTicks = 0
	}
	c.byTime[ts] = candle

	if candlesReachedEnd(c.byTime, c.endMs, c.barPeriodMs) {
		c.finishLocked(nil)
		return
	}

	if candlesSeenStart(c.byTime, c.startMs, c.barPeriodMs) {
		c.idleTicks++
		if c.idleTicks >= 3 {
			c.finishLocked(nil)
		}
		return
	}

	c.idleTicks++
	if c.idleTicks >= 100 {
		if len(c.byTime) == 0 {
			c.finishLocked(fmt.Errorf("tastytrade: no candles received for %s", c.candleSymbol))
		} else {
			c.finishLocked(nil)
		}
	}
}

func (c *candleCollector) finish(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finishLocked(err)
}

func (c *candleCollector) finishLocked(err error) {
	select {
	case <-c.done:
	default:
		c.err = err
		close(c.done)
	}
}

func (c *candleCollector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.byTime)
}

func (c *candleCollector) result() []Candle {
	c.mu.Lock()
	defer c.mu.Unlock()
	return sortCandles(c.byTime)
}
