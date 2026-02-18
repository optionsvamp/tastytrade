package tastytrade

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
