package tastytrade

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	baseURL       = "https://api.tastytrade.com"
	defaultAgent  = "tastytrade-go/1.0"
	bearerPrefix  = "Bearer "
)

// TastytradeAPI represents the Tastytrade API client
type TastytradeAPI struct {
	httpClient *http.Client
	authToken  string
	host       string
	apiVersion string // API version for Accept-Version header (e.g., "20250715")
	userAgent  string // User-Agent header (required by API; format <product>/<version>)

	// OAuth2: used for token refresh and auto-refresh
	oauth2Mu           sync.RWMutex
	oauth2RefreshMu    sync.Mutex
	oauth2RefreshToken string
	oauth2ClientID     string
	oauth2ClientSecret string
	oauth2ExpiresAt    time.Time
	oauth2RefreshDone  chan struct{}

	// DXLink quote tokens are reused across historical fetches (valid ~15m with OAuth).
	quoteTokensMu      sync.RWMutex
	quoteTokens        QuoteTokens
	quoteTokensExpires time.Time
}

// NewTastytradeAPI creates a new instance of TastytradeAPI
func NewTastytradeAPI(hosts ...string) *TastytradeAPI {
	host := baseURL
	if len(hosts) > 0 {
		host = hosts[0]
	}
	return &TastytradeAPI{
		httpClient: &http.Client{Timeout: 10 * time.Second},
		host:       host,
		userAgent:  defaultAgent,
	}
}

// SetUserAgent sets the User-Agent header for all requests. Format must be <product>/<version>.
func (api *TastytradeAPI) SetUserAgent(agent string) {
	api.userAgent = agent
}

// getAuthHeader returns the value for the Authorization header (Bearer token).
func (api *TastytradeAPI) getAuthHeader() string {
	api.oauth2Mu.RLock()
	tok := api.authToken
	api.oauth2Mu.RUnlock()
	if tok == "" {
		return ""
	}
	if strings.HasPrefix(tok, bearerPrefix) {
		return tok
	}
	return bearerPrefix + tok
}

// setCommonHeaders sets User-Agent, Accept, Authorization (Bearer token), and optional Accept-Version and Content-Type.
func (api *TastytradeAPI) setCommonHeaders(req *http.Request, contentType string) {
	if api.userAgent != "" {
		req.Header.Set("User-Agent", api.userAgent)
	}
	req.Header.Set("Accept", "application/json")
	if auth := api.getAuthHeader(); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if api.apiVersion != "" {
		req.Header.Set("Accept-Version", api.apiVersion)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
}

// SetAPIVersion sets the API version for subsequent requests.
// If version is empty, the header will not be sent (defaults to 20250714).
// Example: api.SetAPIVersion("20250715")
func (api *TastytradeAPI) SetAPIVersion(version string) {
	api.apiVersion = version
}

// fetchData sends a GET request to the specified URL with authorization
func (api *TastytradeAPI) fetchData(url string) (map[string]interface{}, error) {
	api.ensureOAuth2Fresh()
	data, err := api.fetchDataOnce(url)
	if !api.isUnauthorized(err) {
		return data, err
	}
	api.oauth2Mu.RLock()
	hasOAuth := api.oauth2RefreshToken != "" && api.oauth2ClientID != ""
	api.oauth2Mu.RUnlock()
	if !hasOAuth {
		return data, err
	}
	if refreshErr := api.RefreshOAuth2(); refreshErr != nil {
		return nil, fmt.Errorf("%w (oauth refresh: %v)", err, refreshErr)
	}
	return api.fetchDataOnce(url)
}

func (api *TastytradeAPI) fetchDataOnce(url string) (map[string]interface{}, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	api.setCommonHeaders(req, "")

	resp, err := api.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if err := api.checkHTTPStatus(resp.StatusCode); err != nil {
		return nil, err
	}

	var data map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	return data, nil
}

func (api *TastytradeAPI) checkHTTPStatus(code int) error {
	if code == http.StatusUnauthorized {
		return fmt.Errorf("client error occurred: status code %d", code)
	}
	if code >= 400 && code < 500 {
		return fmt.Errorf("client error occurred: status code %d", code)
	}
	if code >= 500 {
		return fmt.Errorf("server error occurred: status code %d", code)
	}
	return nil
}

func (api *TastytradeAPI) isUnauthorized(err error) bool {
	return err != nil && strings.Contains(err.Error(), "status code 401")
}

func (api *TastytradeAPI) retryAfterOAuthRefresh(err error, retry func() error) error {
	if !api.isUnauthorized(err) {
		return err
	}
	api.oauth2Mu.RLock()
	hasOAuth := api.oauth2RefreshToken != "" && api.oauth2ClientID != ""
	api.oauth2Mu.RUnlock()
	if !hasOAuth {
		return err
	}
	if refreshErr := api.RefreshOAuth2(); refreshErr != nil {
		return fmt.Errorf("%w (oauth refresh: %v)", err, refreshErr)
	}
	return retry()
}

// Helper function to fetch and unmarshal data
func (api *TastytradeAPI) fetchDataAndUnmarshal(urlVal string, v interface{}) error {
	api.ensureOAuth2Fresh()
	err := api.fetchDataAndUnmarshalOnce(urlVal, v)
	return api.retryAfterOAuthRefresh(err, func() error {
		return api.fetchDataAndUnmarshalOnce(urlVal, v)
	})
}

func (api *TastytradeAPI) fetchDataAndUnmarshalOnce(urlVal string, v interface{}) error {
	req, err := http.NewRequest("GET", urlVal, nil)
	if err != nil {
		return err
	}
	api.setCommonHeaders(req, "")

	resp, err := api.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if err := api.checkHTTPStatus(resp.StatusCode); err != nil {
		return err
	}

	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return err
	}

	return nil
}

// fetchInstrumentData sends a GET request to an instrument endpoint with authorization and Accept-Version header.
// This is used specifically for instrument endpoints that support versioning.
func (api *TastytradeAPI) fetchInstrumentData(url string) (map[string]interface{}, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	api.setCommonHeaders(req, "")

	resp, err := api.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return nil, fmt.Errorf("client error occurred: status code %d", resp.StatusCode)
	} else if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("server error occurred: status code %d", resp.StatusCode)
	}

	var data map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	return data, nil
}
