package tastytrade

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSetAccessToken(t *testing.T) {
	api := NewTastytradeAPI()
	api.SetAccessToken("my-token")
	if api.getAuthHeader() != "Bearer my-token" {
		t.Errorf("getAuthHeader() = %q, want Bearer my-token", api.getAuthHeader())
	}
}

func TestAuthenticateOAuth2(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/oauth/token" {
			t.Errorf("unexpected path %s", req.URL.Path)
		}
		if h := req.Header.Get("Content-Type"); h != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", h)
		}
		if h := req.Header.Get("User-Agent"); h == "" {
			t.Error("User-Agent not set")
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.Write([]byte(`{"access-token":"at123","refresh-token":"rt456","expires-in":900,"token-type":"Bearer"}`))
	}))
	defer server.Close()

	api := NewTastytradeAPI(server.URL)
	err := api.AuthenticateOAuth2("client", "secret", "refresh")
	if err != nil {
		t.Fatal(err)
	}
	if api.getAuthHeader() != "Bearer at123" {
		t.Errorf("getAuthHeader() = %q, want Bearer at123", api.getAuthHeader())
	}
}

func TestRefreshOAuth2ForcesNewTokenEvenWhenCached(t *testing.T) {
	var tokenCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/oauth/token" {
			t.Errorf("unexpected path %s", req.URL.Path)
		}
		atomic.AddInt32(&tokenCalls, 1)
		rw.Header().Set("Content-Type", "application/json")
		rw.Write([]byte(`{"access-token":"at-new","refresh-token":"rt456","expires-in":900,"token-type":"Bearer"}`))
	}))
	defer server.Close()

	api := NewTastytradeAPI(server.URL)
	if err := api.AuthenticateOAuth2("client", "secret", "refresh"); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&tokenCalls) != 1 {
		t.Fatalf("expected 1 token call, got %d", tokenCalls)
	}

	// Simulate a still-valid cached bearer (AuthenticateOAuth2 would skip refresh).
	api.oauth2Mu.Lock()
	api.oauth2ExpiresAt = time.Now().Add(10 * time.Minute)
	api.oauth2Mu.Unlock()

	if err := api.RefreshOAuth2(); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&tokenCalls) != 2 {
		t.Fatalf("RefreshOAuth2 should force /oauth/token even when cache looks valid, got %d calls", tokenCalls)
	}
	if api.getAuthHeader() != "Bearer at-new" {
		t.Fatalf("getAuthHeader() = %q, want Bearer at-new", api.getAuthHeader())
	}
}
