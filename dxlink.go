package tastytrade

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Candle is an OHLCV bar from DXLink.
type Candle struct {
	Symbol    string
	Timestamp time.Time
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    int64
}

func parseFeedCandles(msg map[string]interface{}, out map[int64]Candle, startMs, endMs int64) int {
	dataRaw, ok := msg["data"].([]interface{})
	if !ok || len(dataRaw) < 2 {
		return 0
	}
	eventType, _ := dataRaw[0].(string)
	if eventType != "Candle" {
		return 0
	}
	fields, ok := dataRaw[1].([]interface{})
	if !ok {
		return 0
	}

	added := 0
	for len(fields) >= 7 {
		symbol, _ := fields[0].(string)
		ts := toInt64(fields[1])
		open := toFloat(fields[2])
		high := toFloat(fields[3])
		low := toFloat(fields[4])
		closePx := toFloat(fields[5])
		vol := toInt64(fields[6])
		fields = fields[7:]

		if math.IsNaN(open) || ts == 0 {
			continue
		}
		if ts < startMs || ts > endMs {
			continue
		}

		out[ts] = Candle{
			Symbol:    symbol,
			Timestamp: time.UnixMilli(ts).UTC(),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closePx,
			Volume:    vol,
		}
		added++
	}
	return added
}

func sortCandles(byTime map[int64]Candle) []Candle {
	if len(byTime) == 0 {
		return nil
	}
	times := make([]int64, 0, len(byTime))
	for ts := range byTime {
		times = append(times, ts)
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	out := make([]Candle, len(times))
	for i, ts := range times {
		out[i] = byTime[ts]
	}
	return out
}

func candleBarPeriod(candleSymbol string) time.Duration {
	const marker = "{="
	idx := strings.Index(candleSymbol, marker)
	if idx < 0 {
		return time.Minute
	}
	interval := strings.TrimSuffix(candleSymbol[idx+len(marker):], "}")
	switch interval {
	case "m", "1m":
		return time.Minute
	case "5m":
		return 5 * time.Minute
	case "15m":
		return 15 * time.Minute
	case "30m":
		return 30 * time.Minute
	case "1h", "60m":
		return time.Hour
	case "1d":
		return 24 * time.Hour
	default:
		return time.Minute
	}
}

func candlesReachedEnd(byTime map[int64]Candle, endMs, barPeriodMs int64) bool {
	if len(byTime) == 0 {
		return false
	}
	target := endMs - barPeriodMs
	for ts := range byTime {
		if ts >= target {
			return true
		}
	}
	return false
}

func candlesSeenStart(byTime map[int64]Candle, startMs, barPeriodMs int64) bool {
	limit := startMs + barPeriodMs
	for ts := range byTime {
		if ts <= limit {
			return true
		}
	}
	return false
}

func toFloat(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		if n == "NaN" || n == "" {
			return math.NaN()
		}
		f, _ := strconv.ParseFloat(n, 64)
		return f
	default:
		return math.NaN()
	}
}

func toInt64(v interface{}) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	default:
		return 0
	}
}
