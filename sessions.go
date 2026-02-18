package tastytrade

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// User represents user information returned after authentication.
type User struct {
	Email       string `json:"email"`        // User's email address
	Username    string `json:"username"`     // Username
	ExternalID  string `json:"external-id"`  // External identifier
	IsConfirmed bool   `json:"is-confirmed"` // Whether the account is confirmed
}

// AuthData represents authentication data returned by the Authenticate endpoint.
// It contains user information and a session token for subsequent API requests.
type AuthData struct {
	User         User   `json:"user"`          // User information
	SessionToken string `json:"session-token"` // Session token for API authentication
}

// AuthResponse represents the response structure returned by Authenticate.
// It contains authentication data and context information.
type AuthResponse struct {
	Data    AuthData `json:"data"`    // Authentication data
	Context string   `json:"context"` // API context identifier
}

// sessionErrorMessage extracts an error message from a failed session API response body.
func sessionErrorMessage(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return string(body)
	}
	// error.message or error["message"], or dasherized error-message
	if errObj, ok := raw["error"]; ok && errObj != nil {
		if errMap, ok := errObj.(map[string]interface{}); ok {
			for _, k := range []string{"message", "error-message", "error_description"} {
				if v, ok := errMap[k]; ok && v != nil {
					if s, ok := v.(string); ok && s != "" {
						return s
					}
				}
			}
		}
	}
	return string(body)
}

// Authenticate authenticates the client with the Tastytrade API using username and password
// (POST /sessions). On success, the session token is stored and sent as Bearer token on
// subsequent requests. If you get "The request token is missing" or 400, the session
// endpoint may require an additional token or be restricted; use OAuth2 (AuthenticateOAuth2
// with a refresh token from the Tastytrade UI) instead.
func (api *TastytradeAPI) Authenticate(username, password string) error {
	authURL := fmt.Sprintf("%s/sessions", api.host)
	authData := map[string]string{
		"login":    username,
		"password": password,
	}
	authBody, err := json.Marshal(authData)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", authURL, bytes.NewReader(authBody))
	if err != nil {
		return err
	}
	api.setCommonHeaders(req, "application/json")

	resp, err := api.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		msg := sessionErrorMessage(body)
		if msg != "" {
			return fmt.Errorf("authentication failed: status code %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("authentication failed: status code %d", resp.StatusCode)
	}

	authResponse := AuthResponse{}
	if err := json.NewDecoder(resp.Body).Decode(&authResponse); err != nil {
		return err
	}

	api.oauth2Mu.Lock()
	api.authToken = authResponse.Data.SessionToken
	api.oauth2RefreshToken = ""
	api.oauth2ExpiresAt = time.Time{}
	api.oauth2Mu.Unlock()
	return nil
}
