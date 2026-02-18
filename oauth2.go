package tastytrade

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	// DefaultTokenLifetime is the nominal access token lifetime (15 minutes per API).
	// Refresh slightly before expiry to avoid 401s.
	DefaultTokenLifetime = 14 * time.Minute
)

// OAuth2TokenResponse is the response from POST /oauth/token.
// Supports both dasherized (access-token) and snake_case (access_token) keys.
type OAuth2TokenResponse struct {
	AccessToken  string `json:"access-token"`  // or "access_token"
	RefreshToken string `json:"refresh-token"` // or "refresh_token"
	ExpiresIn    int    `json:"expires-in"`    // or "expires_in"
	TokenType    string `json:"token-type"`    // or "token_type"
}

// OAuth2TokenError is the error body from /oauth/token on failure.
type OAuth2TokenError struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error-description"`
}

// AuthenticateOAuth2 obtains an access token using a refresh token and stores it
// for use in subsequent API requests. You must have an OAuth client registered
// with Tastytrade (client ID and client secret). Access tokens expire in 15 minutes;
// use RefreshOAuth2 or enable auto-refresh to renew.
func (api *TastytradeAPI) AuthenticateOAuth2(clientID, clientSecret, refreshToken string) error {
	return api.oauth2Token(clientID, clientSecret, "refresh_token", refreshToken, "", nil)
}

// AuthenticateOAuth2Password is not supported by Tastytrade's OAuth2 endpoint (grant type "password" is rejected).
// Use Authenticate (session) for username/password, or obtain a refresh token via the Tastytrade UI and use AuthenticateOAuth2.
func (api *TastytradeAPI) AuthenticateOAuth2Password(clientID, clientSecret, username, password string) error {
	_ = clientID
	_ = clientSecret
	_ = username
	_ = password
	return fmt.Errorf("oauth2 password grant is not supported by Tastytrade; use session auth (Authenticate) or obtain a refresh token and use AuthenticateOAuth2")
}

// oauth2Token calls POST /oauth/token with the given grant type and optional extra params.
func (api *TastytradeAPI) oauth2Token(clientID, clientSecret, grantType, refreshToken, scope string, extra map[string]string) error {
	tokenURL := fmt.Sprintf("%s/oauth/token", api.host)
	body := url.Values{}
	body.Set("grant_type", grantType)
	body.Set("client_id", clientID)
	body.Set("client_secret", clientSecret)
	if refreshToken != "" {
		body.Set("refresh_token", refreshToken)
	}
	if scope != "" {
		body.Set("scope", scope)
	}
	for k, v := range extra {
		body.Set(k, v)
	}

	req, err := http.NewRequest("POST", tokenURL, bytes.NewBufferString(body.Encode()))
	if err != nil {
		return err
	}
	api.setCommonHeaders(req, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := api.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		var errRaw map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&errRaw)
		code := oauth2String(errRaw, "error", "code")
		desc := oauth2String(errRaw, "error-description", "error_description", "message")
		if code != "" || desc != "" {
			return fmt.Errorf("oauth2 token failed: status %d: %s - %s", resp.StatusCode, code, desc)
		}
		return fmt.Errorf("oauth2 token failed: status %d (response: %v)", resp.StatusCode, errRaw)
	}

	var raw map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return err
	}
	accessToken := oauth2String(raw, "access-token", "access_token")
	if accessToken == "" {
		return fmt.Errorf("oauth2 response missing access-token / access_token")
	}
	refreshTok := oauth2String(raw, "refresh-token", "refresh_token")
	expiresIn := oauth2Int(raw, "expires-in", "expires_in")
	if expiresIn <= 0 {
		expiresIn = 900 // 15 min default
	}

	api.setOAuth2Tokens(accessToken, refreshTok, expiresIn, clientID, clientSecret)
	return nil
}

func oauth2String(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func oauth2Int(m map[string]interface{}, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			}
		}
	}
	return 0
}

// RefreshOAuth2 refreshes the access token using the stored refresh token and client credentials.
// Call when you receive 401 Unauthorized or before the token expires. If auto-refresh is enabled,
// this is called automatically.
func (api *TastytradeAPI) RefreshOAuth2() error {
	api.oauth2Mu.Lock()
	clientID := api.oauth2ClientID
	clientSecret := api.oauth2ClientSecret
	refreshToken := api.oauth2RefreshToken
	api.oauth2Mu.Unlock()

	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return fmt.Errorf("oauth2 refresh: missing client credentials or refresh token")
	}
	return api.AuthenticateOAuth2(clientID, clientSecret, refreshToken)
}

// SetAccessToken sets the Bearer token used for API requests directly.
// Use for testing or when you obtain the token elsewhere. No refresh is performed.
func (api *TastytradeAPI) SetAccessToken(token string) {
	api.oauth2Mu.Lock()
	defer api.oauth2Mu.Unlock()
	api.authToken = token
	api.oauth2RefreshToken = ""
	api.oauth2ExpiresAt = time.Time{}
}

// setOAuth2Tokens stores OAuth2 tokens and optionally starts background refresh.
func (api *TastytradeAPI) setOAuth2Tokens(access, refresh string, expiresIn int, clientID, clientSecret string) {
	api.oauth2Mu.Lock()
	api.authToken = access
	api.oauth2RefreshToken = refresh
	api.oauth2ClientID = clientID
	api.oauth2ClientSecret = clientSecret
	if expiresIn > 0 {
		api.oauth2ExpiresAt = time.Now().Add(time.Duration(expiresIn) * time.Second)
	} else {
		api.oauth2ExpiresAt = time.Now().Add(DefaultTokenLifetime)
	}
	api.oauth2Mu.Unlock()

	if api.oauth2RefreshToken != "" && api.oauth2ClientID != "" && api.oauth2ClientSecret != "" {
		api.startOAuth2AutoRefresh()
	}
}

// startOAuth2AutoRefresh runs a goroutine that refreshes the token before expiry.
func (api *TastytradeAPI) startOAuth2AutoRefresh() {
	api.oauth2Mu.Lock()
	if api.oauth2RefreshDone != nil {
		api.oauth2Mu.Unlock()
		return
	}
	done := make(chan struct{})
	api.oauth2RefreshDone = done
	api.oauth2Mu.Unlock()

	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				api.oauth2Mu.Lock()
				exp := api.oauth2ExpiresAt
				api.oauth2Mu.Unlock()
				if time.Until(exp) < 5*time.Minute {
					_ = api.RefreshOAuth2()
				}
			}
		}
	}()
}

// StopOAuth2AutoRefresh stops the background token refresh goroutine.
// Call when shutting down the client to avoid leaks.
func (api *TastytradeAPI) StopOAuth2AutoRefresh() {
	api.oauth2Mu.Lock()
	defer api.oauth2Mu.Unlock()
	if api.oauth2RefreshDone != nil {
		close(api.oauth2RefreshDone)
		api.oauth2RefreshDone = nil
	}
}
