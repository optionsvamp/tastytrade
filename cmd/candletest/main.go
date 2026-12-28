// candletest verifies OAuth + DXLink historical candles for a futures product.
//
// Required env vars (OAuth2):
//
//	TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, TT_OAUTH_REFRESH_TOKEN
//
// Run from repo root:
//
//	go run ./cmd/candletest -symbol /ES -interval 5m -days 1
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/optionsvamp/tastytrade"
)

func main() {
	symbol := flag.String("symbol", "/ES", "Futures product symbol (e.g. /ES)")
	interval := flag.String("interval", "5m", "Candle interval (e.g. 5m, 1h, 1d)")
	days := flag.Int("days", 1, "Number of days of history to fetch")
	flag.Parse()

	api := tastytrade.NewTastytradeAPI()
	api.SetAPIVersion("20250715")

	if err := authOAuth2(api); err != nil {
		fmt.Fprintf(os.Stderr, "OAuth2 auth failed: %v\n", err)
		os.Exit(1)
	}

	streamer, err := api.ResolveActiveFutureStreamerSymbol(*symbol)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Resolve streamer symbol: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Streamer symbol: %s\n", streamer)

	end := time.Now().UTC()
	start := end.AddDate(0, 0, -*days)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	candles, err := api.GetHistoricalCandles(ctx, streamer, *interval, start, end)
	if err != nil {
		fmt.Fprintf(os.Stderr, "GetHistoricalCandles: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Received %d candles (%s to %s)\n", len(candles), start.Format(time.RFC3339), end.Format(time.RFC3339))
	for i, c := range candles {
		if i >= 5 && len(candles)-i > 3 {
			if i == 5 {
				fmt.Println("  ...")
			}
			continue
		}
		fmt.Printf("  %s O=%.2f H=%.2f L=%.2f C=%.2f V=%d\n",
			c.Timestamp.Format(time.RFC3339), c.Open, c.High, c.Low, c.Close, c.Volume)
	}
}

func authOAuth2(api *tastytrade.TastytradeAPI) error {
	clientID := os.Getenv("TT_OAUTH_CLIENT_ID")
	clientSecret := os.Getenv("TT_OAUTH_CLIENT_SECRET")
	refreshToken := os.Getenv("TT_OAUTH_REFRESH_TOKEN")
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return fmt.Errorf("set TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, TT_OAUTH_REFRESH_TOKEN")
	}
	return api.AuthenticateOAuth2(clientID, clientSecret, refreshToken)
}
