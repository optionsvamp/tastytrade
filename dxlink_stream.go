package tastytrade

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// CandleSubscription is a live/historical candle feed on a persistent DXLink session.
type CandleSubscription struct {
	StreamerSymbol string
	Interval       string
	FromTime       time.Time
}

// CandleHandler is invoked for each candle received on the stream.
type CandleHandler func(Candle)

// CandleStreamer maintains a persistent DXLink connection and candle subscriptions.
type CandleStreamer struct {
	api          *TastytradeAPI
	subs         []CandleSubscription
	onCandle     CandleHandler
	reconnectMin time.Duration
	reconnectMax time.Duration

	mu            sync.RWMutex
	connected     bool
	lastCandleAt  time.Time
	lastConnectAt time.Time
}

// NewCandleStreamer creates a streamer. Call Run to start the connection loop.
func NewCandleStreamer(api *TastytradeAPI, subs []CandleSubscription, onCandle CandleHandler) *CandleStreamer {
	return &CandleStreamer{
		api:          api,
		subs:         subs,
		onCandle:     onCandle,
		reconnectMin: 2 * time.Second,
		reconnectMax: 30 * time.Second,
	}
}

// Healthy reports whether the stream recently delivered candles.
func (s *CandleStreamer) Healthy(within time.Duration) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.connected {
		return false
	}
	if s.lastCandleAt.IsZero() {
		return time.Since(s.lastConnectAt) < 2*time.Minute
	}
	return time.Since(s.lastCandleAt) <= within
}

// Connected reports whether a DXLink session is currently open.
func (s *CandleStreamer) Connected() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connected
}

// LastCandleAt returns the timestamp of the most recently received candle event.
func (s *CandleStreamer) LastCandleAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastCandleAt
}

// Run keeps a persistent DXLink session alive until ctx is cancelled.
func (s *CandleStreamer) Run(ctx context.Context) error {
	backoff := s.reconnectMin
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		err := s.runSession(ctx)
		s.setConnected(false)

		if ctx.Err() != nil {
			return ctx.Err()
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < s.reconnectMax {
			backoff *= 2
			if backoff > s.reconnectMax {
				backoff = s.reconnectMax
			}
		}
		if err != nil {
			fmt.Printf("tastytrade streamer: session ended: %v; reconnecting in %s\n", err, backoff)
		}
	}
}

func (s *CandleStreamer) setConnected(v bool) {
	s.mu.Lock()
	s.connected = v
	if v {
		s.lastConnectAt = time.Now()
	}
	s.mu.Unlock()
}

func (s *CandleStreamer) markCandle() {
	s.mu.Lock()
	s.lastCandleAt = time.Now()
	s.mu.Unlock()
}

func (s *CandleStreamer) runSession(ctx context.Context) error {
	if len(s.subs) == 0 {
		return fmt.Errorf("tastytrade streamer: no subscriptions")
	}

	// Access tokens expire every ~15m; refresh before each (re)connect.
	_ = s.api.RefreshOAuth2()

	tokens, err := s.api.GetQuoteTokens()
	if err != nil {
		return fmt.Errorf("quote tokens: %w", err)
	}

	conn, err := websocket.Dial(tokens.DXLinkURL, "", "http://localhost/")
	if err != nil {
		return fmt.Errorf("dxlink dial: %w", err)
	}
	defer conn.Close()

	s.setConnected(true)
	defer s.setConnected(false)

	readDeadline := func() {
		_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
	}
	readDeadline()

	if err := dxSend(conn, map[string]interface{}{
		"type":                   "SETUP",
		"channel":                0,
		"keepaliveTimeout":       60,
		"acceptKeepaliveTimeout": 60,
		"version":                "0.1-tastytrade-go/1.0",
	}); err != nil {
		return err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "SETUP"
	}); err != nil {
		return err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "AUTH_STATE" && msg["state"] == "UNAUTHORIZED"
	}); err != nil {
		return err
	}
	if err := dxSend(conn, map[string]interface{}{
		"type":    "AUTH",
		"channel": 0,
		"token":   tokens.Token,
	}); err != nil {
		return err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "AUTH_STATE" && msg["state"] == "AUTHORIZED"
	}); err != nil {
		return fmt.Errorf("dxlink auth failed: %w", err)
	}

	const feedChannel = 1
	if err := dxSend(conn, map[string]interface{}{
		"type":       "CHANNEL_REQUEST",
		"channel":    feedChannel,
		"service":    "FEED",
		"parameters": map[string]string{"contract": "AUTO"},
	}); err != nil {
		return err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "CHANNEL_OPENED"
	}); err != nil {
		return err
	}
	if err := dxSend(conn, map[string]interface{}{
		"channel":                 feedChannel,
		"type":                    "FEED_SETUP",
		"acceptAggregationPeriod": 0.1,
		"acceptDataFormat":        "COMPACT",
		"acceptEventFields": map[string][]string{
			"Candle": {"eventSymbol", "time", "open", "high", "low", "close", "volume"},
		},
	}); err != nil {
		return err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "FEED_CONFIG"
	}); err != nil {
		return err
	}

	add := make([]map[string]interface{}, 0, len(s.subs))
	for _, sub := range s.subs {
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
	if err := dxSend(conn, map[string]interface{}{
		"channel": feedChannel,
		"type":    "FEED_SUBSCRIPTION",
		"add":     add,
	}); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		msg, err := dxRecv(conn)
		if err != nil {
			return err
		}
		readDeadline()

		switch msg["type"] {
		case "FEED_DATA":
			s.dispatchFeedData(msg)
		case "KEEPALIVE":
			readDeadline()
			_ = dxSend(conn, map[string]interface{}{"type": "KEEPALIVE", "channel": 0})
		}
	}
}

func (s *CandleStreamer) dispatchFeedData(msg map[string]interface{}) {
	if s.onCandle == nil {
		return
	}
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

		s.markCandle()
		s.onCandle(Candle{
			Symbol:    symbol,
			Timestamp: time.UnixMilli(ts).UTC(),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closePx,
			Volume:    vol,
		})
	}
}
