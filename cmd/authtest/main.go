// authtest is a small CLI to verify Tastytrade API authentication (session or OAuth2).
//
// Session auth (default):
//   TT_USER and TT_PASSWORD must be set.
//
// OAuth2 (refresh token; obtain refresh token via Tastytrade UI):
//   TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, TT_OAUTH_REFRESH_TOKEN must be set.
//
// Run from repo root:
//   go run ./cmd/authtest
//   go run ./cmd/authtest -auth=oauth2
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/optionsvamp/tastytrade"
)

func main() {
	authMode := flag.String("auth", "session", "Auth mode: session, oauth2")
	flag.Parse()

	api := tastytrade.NewTastytradeAPI()
	api.SetAPIVersion("20250715")

	switch *authMode {
	case "session":
		if err := authSession(api); err != nil {
			fmt.Fprintf(os.Stderr, "Session auth failed: %v\n", err)
			os.Exit(1)
		}
	case "oauth2":
		if err := authOAuth2(api); err != nil {
			fmt.Fprintf(os.Stderr, "OAuth2 auth failed: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "Unknown -auth=%q. Use: session, oauth2\n", *authMode)
		os.Exit(1)
	}

	// Prove the token works: list accounts
	accounts, err := api.ListCustomerAccounts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "API call failed (token may be invalid): %v\n", err)
		os.Exit(1)
	}

	fmt.Println("OK Authenticated")
	fmt.Printf("  Accounts: %d\n", len(accounts.Data.Items))
	for _, item := range accounts.Data.Items {
		fmt.Printf("    - %s  %s\n", item.Account.AccountNumber, item.Account.Nickname)
	}
}

func authSession(api *tastytrade.TastytradeAPI) error {
	user := os.Getenv("TT_USER")
	pass := os.Getenv("TT_PASSWORD")
	if user == "" || pass == "" {
		return fmt.Errorf("set TT_USER and TT_PASSWORD for session auth")
	}
	return api.Authenticate(user, pass)
}

func authOAuth2(api *tastytrade.TastytradeAPI) error {
	clientID := os.Getenv("TT_OAUTH_CLIENT_ID")
	clientSecret := os.Getenv("TT_OAUTH_CLIENT_SECRET")
	refreshToken := os.Getenv("TT_OAUTH_REFRESH_TOKEN")
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return fmt.Errorf("set TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, TT_OAUTH_REFRESH_TOKEN for OAuth2")
	}
	return api.AuthenticateOAuth2(clientID, clientSecret, refreshToken)
}
