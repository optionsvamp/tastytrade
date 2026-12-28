package tastytrade

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// GetHistoricalCandles fetches OHLCV bars for a streamer symbol over DXLink.
// streamerSymbol is the DXFeed streamer symbol (e.g. "/ESM26:XCME" from Future.StreamerSymbol).
// interval is a DXLink candle period such as "5m", "1h", or "1d".
func (api *TastytradeAPI) GetHistoricalCandles(ctx context.Context, streamerSymbol, interval string, start, end time.Time) ([]Candle, error) {
	streamerSymbol = strings.TrimSpace(streamerSymbol)
	interval = strings.TrimSpace(interval)
	if streamerSymbol == "" {
		return nil, fmt.Errorf("tastytrade: streamer symbol is required")
	}
	if interval == "" {
		interval = "1d"
	}

	tokens, err := api.GetQuoteTokens()
	if err != nil {
		return nil, fmt.Errorf("tastytrade quote tokens: %w", err)
	}

	return FetchCandles(ctx, tokens.DXLinkURL, tokens.Token, streamerSymbol, interval, start, end)
}

// ResolveActiveFutureStreamerSymbol finds the active-month future for a product code
// (e.g. "ES" from "/ES") and returns its streamer symbol for DXLink subscriptions.
func (api *TastytradeAPI) ResolveActiveFutureStreamerSymbol(productCode string) (string, error) {
	productCode = strings.TrimPrefix(strings.TrimSpace(productCode), "/")
	resp, err := api.QueryFutures(&FuturesQueryParams{
		ProductCode: []string{productCode},
	})
	if err != nil {
		return "", fmt.Errorf("tastytrade futures lookup: %w", err)
	}

	for _, f := range resp.Data.Items {
		if f.ActiveMonth && f.StreamerSymbol != "" {
			return f.StreamerSymbol, nil
		}
	}
	for _, f := range resp.Data.Items {
		if f.Active && f.StreamerSymbol != "" {
			return f.StreamerSymbol, nil
		}
	}
	if len(resp.Data.Items) > 0 && resp.Data.Items[0].StreamerSymbol != "" {
		return resp.Data.Items[0].StreamerSymbol, nil
	}
	return "", fmt.Errorf("tastytrade: no streamer symbol found for product %s", productCode)
}
