package tastytrade

import (
	"encoding/json"
	"fmt"
	"time"
)

// QuoteTokens holds DXLink connection details from GET /api-quote-tokens.
type QuoteTokens struct {
	Token     string `json:"token"`
	DXLinkURL string `json:"dxlink-url"`
}

type quoteTokensResponse struct {
	Data QuoteTokens `json:"data"`
}

const quoteTokenCacheTTL = 10 * time.Minute

// GetQuoteTokens returns the DXLink websocket URL and token for market data streaming.
// Requires a valid OAuth or session access token (call Authenticate or AuthenticateOAuth2 first).
// Tokens are cached briefly to avoid an extra HTTP round trip on every historical fetch.
func (api *TastytradeAPI) GetQuoteTokens() (QuoteTokens, error) {
	api.quoteTokensMu.RLock()
	if api.quoteTokens.Token != "" && time.Now().Before(api.quoteTokensExpires) {
		tokens := api.quoteTokens
		api.quoteTokensMu.RUnlock()
		return tokens, nil
	}
	api.quoteTokensMu.RUnlock()

	urlVal := fmt.Sprintf("%s/api-quote-tokens", api.host)

	var response quoteTokensResponse
	if err := api.fetchDataAndUnmarshal(urlVal, &response); err != nil {
		return QuoteTokens{}, err
	}

	if response.Data.Token == "" || response.Data.DXLinkURL == "" {
		// Some responses nest under data with dasherized keys; try generic decode.
		data, err := api.fetchData(urlVal)
		if err != nil {
			return QuoteTokens{}, err
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return QuoteTokens{}, err
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return QuoteTokens{}, err
		}
	}

	if response.Data.Token == "" || response.Data.DXLinkURL == "" {
		return QuoteTokens{}, fmt.Errorf("tastytrade: missing token or dxlink-url in quote token response")
	}

	api.quoteTokensMu.Lock()
	api.quoteTokens = response.Data
	api.quoteTokensExpires = time.Now().Add(quoteTokenCacheTTL)
	api.quoteTokensMu.Unlock()

	return response.Data, nil
}
