package tastytrade

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"golang.org/x/net/websocket"
)

const candleFeedChannel = 1

// CandleSession is an authenticated DXLink feed channel reused across historical fetches.
type CandleSession struct {
	conn *websocket.Conn
}

// OpenCandleSession dials DXLink and completes SETUP/AUTH/FEED handshake once.
func OpenCandleSession(dxURL, dxToken string) (*CandleSession, error) {
	conn, err := websocket.Dial(dxURL, "", "http://localhost/")
	if err != nil {
		return nil, fmt.Errorf("tastytrade dxlink dial: %w", err)
	}

	if err := dxSend(conn, map[string]interface{}{
		"type":                   "SETUP",
		"channel":                0,
		"keepaliveTimeout":       60,
		"acceptKeepaliveTimeout": 60,
		"version":                "0.1-tastytrade-go/1.0",
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "SETUP"
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "AUTH_STATE" && msg["state"] == "UNAUTHORIZED"
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxSend(conn, map[string]interface{}{
		"type":    "AUTH",
		"channel": 0,
		"token":   dxToken,
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "AUTH_STATE" && msg["state"] == "AUTHORIZED"
	}); err != nil {
		conn.Close()
		return nil, fmt.Errorf("tastytrade dxlink auth failed: %w", err)
	}
	if err := dxSend(conn, map[string]interface{}{
		"type":       "CHANNEL_REQUEST",
		"channel":    candleFeedChannel,
		"service":    "FEED",
		"parameters": map[string]string{"contract": "AUTO"},
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "CHANNEL_OPENED"
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxSend(conn, map[string]interface{}{
		"channel":                 candleFeedChannel,
		"type":                    "FEED_SETUP",
		"acceptAggregationPeriod": 0.1,
		"acceptDataFormat":        "COMPACT",
		"acceptEventFields": map[string][]string{
			"Candle": {"eventSymbol", "time", "open", "high", "low", "close", "volume"},
		},
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if err := dxWaitUntil(conn, func(msg map[string]interface{}) bool {
		return msg["type"] == "FEED_CONFIG"
	}); err != nil {
		conn.Close()
		return nil, err
	}

	return &CandleSession{conn: conn}, nil
}

// Close shuts down the underlying websocket.
func (s *CandleSession) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	err := s.conn.Close()
	s.conn = nil
	return err
}

// Fetch streams candles for one symbol/interval/range on the open session.
func (s *CandleSession) Fetch(ctx context.Context, symbol, interval string, start, end time.Time) ([]Candle, error) {
	if s == nil || s.conn == nil {
		return nil, fmt.Errorf("tastytrade: candle session closed")
	}
	if end.IsZero() {
		end = time.Now()
	}
	if start.After(end) {
		return nil, fmt.Errorf("tastytrade: start after end")
	}

	deadline := candleFetchDeadline(start, end)
	_ = s.conn.SetDeadline(time.Now().Add(deadline))

	candleSymbol := fmt.Sprintf("%s{=%s}", symbol, interval)
	if err := dxSend(s.conn, map[string]interface{}{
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

	return collectCandles(ctx, s.conn, candleSymbol, start, end)
}

// FetchCandles opens a one-shot session (legacy path).
func FetchCandles(ctx context.Context, dxURL, dxToken, symbol, interval string, start, end time.Time) ([]Candle, error) {
	session, err := OpenCandleSession(dxURL, dxToken)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.Fetch(ctx, symbol, interval, start, end)
}

func candleFetchDeadline(start, end time.Time) time.Duration {
	const minDeadline = 15 * time.Second
	const maxDeadline = 45 * time.Second

	span := end.Sub(start)
	switch {
	case span <= 6*time.Hour:
		return minDeadline
	case span <= 24*time.Hour:
		return 25 * time.Second
	case span <= 7*24*time.Hour:
		return 35 * time.Second
	default:
		return maxDeadline
	}
}

func collectCandles(ctx context.Context, conn *websocket.Conn, candleSymbol string, start, end time.Time) ([]Candle, error) {
	startMs := start.UnixMilli()
	endMs := end.UnixMilli()
	barPeriodMs := candleBarPeriod(candleSymbol).Milliseconds()
	byTime := make(map[int64]Candle)
	idleTicks := 0

	for {
		select {
		case <-ctx.Done():
			return sortCandles(byTime), ctx.Err()
		default:
		}

		msg, err := dxRecv(conn)
		if err != nil {
			if len(byTime) > 0 {
				return sortCandles(byTime), nil
			}
			return nil, err
		}

		switch msg["type"] {
		case "FEED_DATA":
			added := parseFeedCandles(msg, byTime, startMs, endMs)
			if added > 0 {
				idleTicks = 0
			}
			if candlesReachedEnd(byTime, endMs, barPeriodMs) {
				return sortCandles(byTime), nil
			}
		case "KEEPALIVE":
			_ = dxSend(conn, map[string]interface{}{"type": "KEEPALIVE", "channel": 0})
		}

		if candlesSeenStart(byTime, startMs, barPeriodMs) {
			idleTicks++
			if idleTicks >= 3 {
				return sortCandles(byTime), nil
			}
		} else {
			idleTicks++
			if idleTicks >= 100 {
				break
			}
		}
	}

	if len(byTime) == 0 {
		return nil, fmt.Errorf("tastytrade: no candles received for %s", candleSymbol)
	}
	return sortCandles(byTime), nil
}

func dxSend(conn *websocket.Conn, payload map[string]interface{}) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = conn.Write(b)
	return err
}

func dxRecv(conn *websocket.Conn) (map[string]interface{}, error) {
	var raw string
	if err := websocket.Message.Receive(conn, &raw); err != nil {
		return nil, err
	}
	var msg map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func dxWaitUntil(conn *websocket.Conn, match func(map[string]interface{}) bool) error {
	for i := 0; i < 20; i++ {
		msg, err := dxRecv(conn)
		if err != nil {
			return err
		}
		if match(msg) {
			return nil
		}
	}
	return fmt.Errorf("tastytrade dxlink: timed out waiting for expected message")
}
