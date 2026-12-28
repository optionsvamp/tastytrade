# authtest — CLI to test Tastytrade API auth

Small CLI to verify **session** or **OAuth2** authentication and that the token works (lists your accounts).

## Build and run

From the repo root:

```bash
go run ./cmd/authtest
```

Or build then run:

```bash
go build -o authtest ./cmd/authtest
./authtest
```

## Session auth (default: `-auth=session`)

Uses `POST /sessions` with username and password. If you get **"The request token is missing"** or 400, the session endpoint may no longer be available for your account—use OAuth2 (`-auth=oauth2`) instead.

```bash
export TT_USER=your_username
export TT_PASSWORD=your_password
go run ./cmd/authtest
# or explicitly:
go run ./cmd/authtest -auth=session
```

## OAuth2 (refresh token: `-auth=oauth2`)

Uses `POST /oauth/token` with a refresh token. Requires an OAuth app registered with Tastytrade. The refresh token must be obtained via the Tastytrade UI (password grant is not supported by the API).

```bash
export TT_OAUTH_CLIENT_ID=your_client_id
export TT_OAUTH_CLIENT_SECRET=your_client_secret
export TT_OAUTH_REFRESH_TOKEN=your_refresh_token
go run ./cmd/authtest -auth=oauth2
```

## Output

On success you’ll see something like:

```
OK Authenticated
  Accounts: 2
    - 3AA14199  My Trading
    - 3AA14200  IRA
```

On failure the command exits with status 1 and an error message.
