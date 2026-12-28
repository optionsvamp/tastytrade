package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image/color"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fogleman/gg"
	"github.com/optionsvamp/tastytrade"
)

// ANSI color codes
const (
	ColorReset       = "\033[0m"
	ColorBrightGreen = "\033[92m"
	ColorDarkGreen   = "\033[32m"
	ColorBrightRed   = "\033[91m"
	ColorDarkRed     = "\033[31m"
	ColorOrange      = "\033[93m"
)

// Discord image colors (RGB)
var (
	DiscordBrightGreen = color.RGBA{R: 0, G: 255, B: 0, A: 255}   // #00FF00
	DiscordDarkGreen   = color.RGBA{R: 0, G: 200, B: 0, A: 255}   // #00C800
	DiscordBrightRed   = color.RGBA{R: 255, G: 0, B: 0, A: 255}   // #FF0000
	DiscordDarkRed     = color.RGBA{R: 200, G: 0, B: 0, A: 255}   // #C80000
	DiscordOrange      = color.RGBA{R: 255, G: 165, B: 0, A: 255} // #FFA500
	DiscordWhite       = color.RGBA{R: 255, G: 255, B: 255, A: 255}
	DiscordGray        = color.RGBA{R: 200, G: 200, B: 200, A: 255}
)

// getBucketColor returns the ANSI color code for a DTE bucket
func getBucketColor(dte int) string {
	switch {
	case dte <= 1:
		return ColorBrightGreen
	case dte <= 7:
		return ColorDarkGreen
	case dte <= 21:
		return ColorReset
	case dte <= 64:
		return ColorBrightRed
	default:
		return ColorDarkRed
	}
}

// getPriceColor returns color for short put prices in 0-7 DTE bucket
func getPriceColor(price float64, dte int, isShort bool) string {
	if !isShort || dte > 7 {
		return ColorReset
	}
	if price <= 2.0 {
		return ColorBrightRed
	}
	if price <= 3.0 {
		return ColorOrange
	}
	return ColorReset
}

// getDeltaColor returns color for short put delta in < 8 DTE bucket
func getDeltaColor(delta float64, dte int, isShort bool, isPut bool) string {
	if !isShort || !isPut || dte >= 8 {
		return ColorReset
	}
	// Use absolute delta for comparison
	absDelta := abs(delta)
	if absDelta >= 0.4 {
		return ColorBrightRed
	}
	if absDelta >= 0.3 {
		return ColorOrange
	}
	return ColorReset
}

// effectiveTheta calculates effective theta for long options with <= 1 DTE
func effectiveTheta(theta float64, markValue float64, dte int, isLong bool) float64 {
	if isLong && dte <= 1 {
		absTheta := abs(theta)
		if absTheta > markValue {
			return sign(theta) * markValue
		}
	}
	return theta
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func sign(x float64) float64 {
	if x < 0 {
		return -1
	}
	return 1
}

// isPutOption checks if an option is a Put by checking optionType and symbol

// sendToDiscordSingle sends a single message to Discord
func sendToDiscordSingle(webhookURL string, content string) error {
	payload := map[string]string{
		"content": content,
	}
	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal JSON: %v", err)
	}

	resp, err := http.Post(webhookURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Read response body for error details
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("discord webhook returned status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// renderReportAsImage renders the report text as a PNG image
func renderReportAsImage(text string) ([]byte, error) {
	const (
		fontSize   = 12
		lineHeight = fontSize * 1.4
		padding    = 20
		charWidth  = 7 // Approximate monospace character width
	)

	lines := strings.Split(text, "\n")

	// Calculate dimensions
	maxWidth := 0
	for _, line := range lines {
		// Handle ANSI color codes in length calculation
		cleanLine := strings.ReplaceAll(line, ColorReset, "")
		cleanLine = strings.ReplaceAll(cleanLine, ColorBrightGreen, "")
		cleanLine = strings.ReplaceAll(cleanLine, ColorDarkGreen, "")
		cleanLine = strings.ReplaceAll(cleanLine, ColorBrightRed, "")
		cleanLine = strings.ReplaceAll(cleanLine, ColorDarkRed, "")
		cleanLine = strings.ReplaceAll(cleanLine, ColorOrange, "")
		if len(cleanLine) > maxWidth {
			maxWidth = len(cleanLine)
		}
	}

	width := maxWidth*charWidth + padding*2
	height := int(float64(len(lines))*lineHeight) + padding*2

	// Create canvas with dark background
	dc := gg.NewContext(width, height)
	dc.SetColor(color.RGBA{R: 20, G: 20, B: 20, A: 255}) // Dark background
	dc.Clear()

	// Try to load a monospace font (platform-specific paths)
	fontPaths := []string{
		// macOS paths
		"/System/Library/Fonts/Monaco.ttf",
		"/System/Library/Fonts/Courier.ttf",
		// Linux paths
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
		"/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
		"/usr/share/fonts/truetype/ttf-dejavu/DejaVuSansMono.ttf",
		"/usr/share/fonts/TTF/DejaVuSansMono.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf",
		// Windows paths (if needed)
		"C:/Windows/Fonts/consola.ttf",
		"C:/Windows/Fonts/cour.ttf",
	}

	fontLoaded := false
	for _, fontPath := range fontPaths {
		if err := dc.LoadFontFace(fontPath, fontSize); err == nil {
			fontLoaded = true
			break
		}
	}

	// If no font loaded, gg will use its default font (no need to set nil)
	if !fontLoaded {
		// gg has a default font, so we can continue without loading one
		// The text might not be perfectly monospace, but it will work
	}

	// Helper to replace emojis with text equivalents
	replaceEmojis := func(text string) string {
		text = strings.ReplaceAll(text, "✓", "[OK]")
		text = strings.ReplaceAll(text, "⚠", "[WARN]")
		text = strings.ReplaceAll(text, "📊", "")
		return text
	}

	// Draw text line by line
	y := float64(padding) + lineHeight

	for _, line := range lines {
		// Skip empty lines
		if strings.TrimSpace(line) == "" {
			y += lineHeight
			continue
		}

		// Replace emojis with text equivalents
		line = replaceEmojis(line)

		// Parse ANSI color codes and draw colored segments
		x := float64(padding)
		currentColor := DiscordWhite

		// Simple ANSI color parsing
		parts := strings.Split(line, ColorReset)
		for _, part := range parts {
			if strings.Contains(part, ColorBrightGreen) || strings.Contains(part, ColorDarkGreen) {
				currentColor = DiscordBrightGreen
				part = strings.ReplaceAll(part, ColorBrightGreen, "")
				part = strings.ReplaceAll(part, ColorDarkGreen, "")
			} else if strings.Contains(part, ColorBrightRed) || strings.Contains(part, ColorDarkRed) {
				currentColor = DiscordBrightRed
				part = strings.ReplaceAll(part, ColorBrightRed, "")
				part = strings.ReplaceAll(part, ColorDarkRed, "")
			} else if strings.Contains(part, ColorOrange) {
				currentColor = DiscordOrange
				part = strings.ReplaceAll(part, ColorOrange, "")
			} else {
				// Check for text-based coloring
				if strings.Contains(part, "[WARN]") {
					currentColor = DiscordOrange
				} else if strings.Contains(part, "[OK]") {
					currentColor = DiscordBrightGreen
				} else if strings.Trim(part, "=") == "" || strings.Trim(part, "-") == "" {
					currentColor = DiscordGray // Separator lines
				} else {
					currentColor = DiscordWhite
				}
			}

			if part != "" {
				dc.SetColor(currentColor)
				dc.DrawString(part, x, y)
				// Approximate width for positioning
				x += float64(len(part)) * float64(charWidth)
			}
		}

		y += lineHeight
	}

	// Encode as PNG
	var buf bytes.Buffer
	if err := dc.EncodePNG(&buf); err != nil {
		return nil, fmt.Errorf("failed to encode PNG: %v", err)
	}

	return buf.Bytes(), nil
}

// sendImageToDiscord sends an image file to Discord webhook
func sendImageToDiscord(webhookURL string, imageData []byte, filename string) error {
	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)

	// Add the file
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return fmt.Errorf("failed to create form file: %v", err)
	}
	_, err = part.Write(imageData)
	if err != nil {
		return fmt.Errorf("failed to write file data: %v", err)
	}

	// Add payload_json with content
	payload := map[string]string{
		"content": "📊 Futures Options Positions Report",
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %v", err)
	}

	payloadField, err := writer.CreateFormField("payload_json")
	if err != nil {
		return fmt.Errorf("failed to create payload field: %v", err)
	}
	_, err = payloadField.Write(payloadJSON)
	if err != nil {
		return fmt.Errorf("failed to write payload: %v", err)
	}

	writer.Close()

	req, err := http.NewRequest("POST", webhookURL, &requestBody)
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("discord webhook returned status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// splitMessage splits a message into chunks that fit within the Discord limit
func splitMessage(content string, maxLength int) []string {
	if len(content) <= maxLength {
		return []string{content}
	}

	var parts []string
	lines := strings.Split(content, "\n")
	var currentPart strings.Builder

	for _, line := range lines {
		// If adding this line would exceed the limit, start a new part
		if currentPart.Len() > 0 && currentPart.Len()+len(line)+1 > maxLength {
			parts = append(parts, currentPart.String())
			currentPart.Reset()
		}

		if currentPart.Len() > 0 {
			currentPart.WriteString("\n")
		}
		currentPart.WriteString(line)
	}

	// Add the last part
	if currentPart.Len() > 0 {
		parts = append(parts, currentPart.String())
	}

	return parts
}

// buildDiscordMessage builds the Discord message content from the output data
// Returns: [0] = summaries message, [1] = positions message (if positions exist)
func buildDiscordMessage(ruleCompliance, positionsTable, netGreeks, accountBalance string) []string {
	var messages []string

	// Helper to clean content (remove headers and separators)
	cleanContent := func(content, headerToRemove string) string {
		lines := strings.Split(content, "\n")
		var cleaned strings.Builder
		for _, line := range lines {
			// Skip header lines
			if strings.Contains(line, headerToRemove) {
				continue
			}
			// Skip separator lines that are just "=" or "-"
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.Trim(trimmed, "=") == "" || strings.Trim(trimmed, "-") == "" {
				continue
			}
			cleaned.WriteString(line)
			cleaned.WriteString("\n")
		}
		return strings.TrimSpace(cleaned.String())
	}

	// Build summaries message (Rule Compliance, Net Greeks, Account Balance)
	var summariesBuilder strings.Builder
	summariesBuilder.WriteString("**📊 Futures Options Positions Report**\n\n")

	// Rule Compliance
	ruleContent := cleanContent(ruleCompliance, "Rule Compliance Summary:")
	if ruleContent != "" {
		summariesBuilder.WriteString("**Rule Compliance:**\n")
		summariesBuilder.WriteString("```text\n")
		summariesBuilder.WriteString(ruleContent)
		summariesBuilder.WriteString("\n```\n\n")
	}

	// Net Greeks
	netContent := cleanContent(netGreeks, "Net Greeks Summary:")
	if netContent != "" {
		summariesBuilder.WriteString("**Net Greeks:**\n")
		summariesBuilder.WriteString("```text\n")
		summariesBuilder.WriteString(netContent)
		summariesBuilder.WriteString("\n```\n\n")
	}

	// Account Balance
	if accountBalance != "" {
		balanceContent := cleanContent(accountBalance, "Account Balance Summary:")
		if balanceContent != "" {
			summariesBuilder.WriteString("**Account Balance:**\n")
			summariesBuilder.WriteString("```text\n")
			summariesBuilder.WriteString(balanceContent)
			summariesBuilder.WriteString("\n```\n")
		}
	}

	summariesMsg := summariesBuilder.String()
	if len(summariesMsg) > 2000 {
		// If summaries are too long, truncate or split (shouldn't happen normally)
		summariesMsg = summariesMsg[:1997] + "..."
	}
	messages = append(messages, summariesMsg)

	// Build positions message separately
	positionsTableTrimmed := strings.TrimSpace(positionsTable)
	if positionsTableTrimmed != "" {
		var positionsBuilder strings.Builder
		positionsBuilder.WriteString("**Positions:**\n")
		positionsBuilder.WriteString("```text\n")
		positionsBuilder.WriteString(positionsTableTrimmed)
		positionsBuilder.WriteString("\n```")

		positionsMsg := positionsBuilder.String()
		// If positions table is too long, we need to split it
		if len(positionsMsg) > 2000 {
			// Split positions table into multiple messages
			lines := strings.Split(positionsTableTrimmed, "\n")
			var currentPart strings.Builder
			partNum := 1

			for _, line := range lines {
				testPart := currentPart.String() + line + "\n"
				testMsg := fmt.Sprintf("**Positions (part %d):**\n```text\n%s```", partNum, testPart)

				if len(testMsg) > 2000 && currentPart.Len() > 0 {
					// Save current part
					msg := fmt.Sprintf("**Positions (part %d):**\n```text\n%s```", partNum, strings.TrimSpace(currentPart.String()))
					messages = append(messages, msg)
					currentPart.Reset()
					partNum++
				}

				currentPart.WriteString(line)
				currentPart.WriteString("\n")
			}

			// Add last part
			if currentPart.Len() > 0 {
				msg := fmt.Sprintf("**Positions (part %d):**\n```text\n%s```", partNum, strings.TrimSpace(currentPart.String()))
				messages = append(messages, msg)
			}
		} else {
			messages = append(messages, positionsMsg)
		}
	}

	return messages
}

func isPutOption(optionType string, symbol string) bool {
	optionTypeUpper := strings.ToUpper(optionType)
	if optionTypeUpper == "PUT" || optionTypeUpper == "P" {
		return true
	}

	// Fallback: check symbol for P followed by digit (strike price)
	if symbol != "" {
		symbolUpper := strings.ToUpper(symbol)
		for i := 0; i < len(symbolUpper)-1; i++ {
			if symbolUpper[i] == 'P' && i+1 < len(symbolUpper) {
				if symbolUpper[i+1] >= '0' && symbolUpper[i+1] <= '9' {
					return true
				}
			}
		}
	}
	return false
}

type positionWithGreeks struct {
	Position         tastytrade.Position
	Delta            float64
	Theta            float64
	Quantity         float64
	ExpirationDate   string
	DaysToExpiration int
	IsShort          bool
	IsLong           bool
	OptionType       string // "Call" or "Put"
	MarkPrice        float64
	EffectiveTheta   float64
	StrikePrice      float64
	SpyBetaFactor    float64 // SPY conversion factor from underlying future
}

type expirationGroup struct {
	ExpirationDate string
	Positions      []positionWithGreeks
	ShortPuts      int
	LongPuts       int
	ShortCalls     int
	LongCalls      int
}

func main() {
	// Parse command-line flags
	accountNumber := flag.String("account", "", "Account number to fetch futures options positions for (e.g., 3AA14199)")
	discordWebhookURL := flag.String("discord-webhook", "", "Optional Discord webhook URL to post results to")
	flag.Parse()

	if *accountNumber == "" {
		log.Fatal("Error: -account flag is required. Specify the account number (e.g., -account 3AA14199)")
	}

	// Normalize account number (uppercase, no spaces)
	normalizedAccount := strings.ToUpper(strings.TrimSpace(*accountNumber))
	if normalizedAccount == "" {
		log.Fatal("Error: Account number cannot be empty")
	}

	// Get credentials from environment
	// Prefer OAuth2 for production/deployment (avoids device challenges)
	oauthClientID := os.Getenv("TT_OAUTH_CLIENT_ID")
	oauthClientSecret := os.Getenv("TT_OAUTH_CLIENT_SECRET")
	oauthRefreshToken := os.Getenv("TT_OAUTH_REFRESH_TOKEN")
	
	username := os.Getenv("TT_USER")
	password := os.Getenv("TT_PASSWORD")

	// Check if OAuth2 credentials are available
	useOAuth2 := oauthClientID != "" && oauthClientSecret != "" && oauthRefreshToken != ""
	
	if !useOAuth2 {
		if username == "" || password == "" {
			log.Fatal("Error: Either OAuth2 credentials (TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, TT_OAUTH_REFRESH_TOKEN) or session credentials (TT_USER, TT_PASSWORD) must be set")
		}
	}

	fmt.Printf("Futures Options Positions Viewer\n")
	fmt.Println(strings.Repeat("=", 50))
	fmt.Println()

	// Initialize API client
	api := tastytrade.NewTastytradeAPI()
	api.SetAPIVersion("20250715")

	// Authenticate
	fmt.Println("Authenticating...")
	var err error
	if useOAuth2 {
		fmt.Println("Using OAuth2 authentication (recommended for production)...")
		err = api.AuthenticateOAuth2(oauthClientID, oauthClientSecret, oauthRefreshToken)
	} else {
		fmt.Println("Using session authentication...")
		err = api.Authenticate(username, password)
		if err != nil {
			// Check if error suggests device challenge
			errMsg := err.Error()
			if strings.Contains(errMsg, "device") || strings.Contains(errMsg, "challenge") || 
			   strings.Contains(errMsg, "request token is missing") || 
			   (strings.Contains(errMsg, "400") && strings.Contains(errMsg, "authentication failed")) {
				log.Fatalf("Authentication failed (possibly device challenge): %v\n\n"+
					"For production/deployment, use OAuth2 authentication instead:\n"+
					"  Set TT_OAUTH_CLIENT_ID, TT_OAUTH_CLIENT_SECRET, and TT_OAUTH_REFRESH_TOKEN\n"+
					"  See README.md for details on obtaining a refresh token.", err)
			}
		}
	}
	if err != nil {
		log.Fatalf("Authentication failed: %v", err)
	}
	fmt.Println("✓ Authenticated")
	fmt.Println()

	// List customer accounts to find the matching account
	fmt.Printf("Fetching account list...\n")
	accountsResponse, err := api.ListCustomerAccounts()
	if err != nil {
		log.Fatalf("Failed to fetch accounts: %v", err)
	}

	// Find the account matching the provided account number
	var targetAccount *tastytrade.AccountContainer
	for i := range accountsResponse.Data.Items {
		if accountsResponse.Data.Items[i].Account.AccountNumber == normalizedAccount {
			targetAccount = &accountsResponse.Data.Items[i]
			break
		}
	}

	if targetAccount == nil {
		log.Fatalf("Error: Account '%s' not found in your account list", normalizedAccount)
	}

	fmt.Printf("✓ Found account: %s (%s)\n", targetAccount.Account.AccountNumber, targetAccount.Account.Nickname)
	fmt.Println()

	// Get account balances
	fmt.Printf("Fetching account balances...\n")
	balancesResponse, balancesErr := api.GetAccountBalances(normalizedAccount)
	if balancesErr != nil {
		log.Printf("Warning: Failed to fetch account balances: %v\n", balancesErr)
		log.Println("Continuing without balance information...")
	} else {
		fmt.Printf("✓ Fetched account balances\n")
		fmt.Println()
	}

	// Get positions for the account
	fmt.Printf("Fetching positions for account %s...\n", normalizedAccount)
	positionsResponse, err := api.GetPositions(normalizedAccount)
	if err != nil {
		log.Fatalf("Failed to fetch positions: %v", err)
	}

	fmt.Printf("✓ Found %d total positions\n", len(positionsResponse.Data.Items))
	fmt.Println()

	// Filter for futures options positions
	futuresOptionsPositions := make([]tastytrade.Position, 0)
	for _, position := range positionsResponse.Data.Items {
		if position.InstrumentType == "Future Option" {
			futuresOptionsPositions = append(futuresOptionsPositions, position)
		}
	}

	if len(futuresOptionsPositions) == 0 {
		fmt.Println("No futures options positions found.")
		return
	}

	// Collect symbols for quote fetching
	futuresOptionSymbols := make([]string, 0, len(futuresOptionsPositions))
	for _, pos := range futuresOptionsPositions {
		futuresOptionSymbols = append(futuresOptionSymbols, pos.Symbol)
	}

	// Fetch quotes for all futures options positions to get Greeks
	fmt.Printf("Fetching quotes for %d futures options positions...\n", len(futuresOptionSymbols))
	quotesResponse, err := api.GetQuotesByType(&tastytrade.QuoteQueryParams{
		FutureOption: futuresOptionSymbols,
	})
	if err != nil {
		log.Printf("Warning: Failed to fetch quotes: %v\n", err)
		log.Println("Continuing without Greeks data...")
	}

	// Create a map of symbol to quote for quick lookup
	quoteMap := make(map[string]tastytrade.QuoteData)
	for _, quote := range quotesResponse.Data.Items {
		quoteMap[quote.Symbol] = quote
	}

	fmt.Printf("✓ Fetched quotes for %d positions\n", len(quoteMap))
	fmt.Println()

	// Helper function to parse string to float64
	parseFloat := func(s string) float64 {
		if s == "" {
			return 0
		}
		val, _ := strconv.ParseFloat(s, 64)
		return val
	}

	// Helper function to parse quantity (handles both string and number formats)
	parseQuantity := func(s string) float64 {
		if s == "" {
			return 0
		}
		// Remove any commas
		s = strings.ReplaceAll(s, ",", "")
		val, _ := strconv.ParseFloat(s, 64)
		return val
	}

	// Fetch future option data for all positions (to get DTE, option type, etc.)
	fmt.Printf("Fetching future option data for positions...\n")
	futureOptionMap := make(map[string]tastytrade.FutureOption) // symbol -> future option data
	for _, pos := range futuresOptionsPositions {
		futureOption, err := api.GetFutureOption(pos.Symbol)
		if err != nil {
			log.Printf("Warning: Failed to fetch future option data for %s: %v\n", pos.Symbol, err)
		} else {
			futureOptionMap[pos.Symbol] = futureOption.Data
		}
	}
	fmt.Printf("✓ Fetched future option data for %d positions\n", len(futureOptionMap))
	fmt.Println()

	// Fetch underlying future data to get ETF equivalent conversion factors
	fmt.Printf("Fetching underlying future data for SPY-beta conversion...\n")
	futureMap := make(map[string]tastytrade.Future) // underlying symbol -> future data
	spyBetaFactorMap := make(map[string]float64)    // underlying symbol -> SPY conversion factor
	for _, pos := range futuresOptionsPositions {
		futureOption, hasFutureOption := futureOptionMap[pos.Symbol]
		if !hasFutureOption || futureOption.UnderlyingSymbol == "" {
			continue
		}
		underlyingSymbol := futureOption.UnderlyingSymbol
		// Skip if we already fetched this underlying
		if _, exists := futureMap[underlyingSymbol]; exists {
			continue
		}
		futureResp, err := api.GetFuture(underlyingSymbol)
		if err != nil {
			log.Printf("Warning: Failed to fetch future data for %s: %v\n", underlyingSymbol, err)
			// Default to 10 if we can't fetch (for /MES)
			spyBetaFactorMap[underlyingSymbol] = 10.0
		} else {
			futureMap[underlyingSymbol] = futureResp.Data
			// Get SPY conversion factor from ETF equivalent
			// For /MES, this should be 10 (10 shares of SPY per /MES contract)
			if futureResp.Data.FutureETFEquivalent.Symbol == "SPY" {
				spyBetaFactorMap[underlyingSymbol] = float64(futureResp.Data.FutureETFEquivalent.ShareQuantity)
			} else {
				// If not SPY equivalent, default to 10 for /MES
				spyBetaFactorMap[underlyingSymbol] = 10.0
			}
		}
	}
	fmt.Printf("✓ Fetched future data for %d unique underlyings\n", len(futureMap))
	fmt.Println()

	// Calculate net delta and net theta
	var netDelta, netTheta, netEffectiveTheta float64
	expirationGroups := make(map[string]*expirationGroup)

	positionsWithGreeks := make([]positionWithGreeks, 0, len(futuresOptionsPositions))

	for _, pos := range futuresOptionsPositions {
		quote, hasQuote := quoteMap[pos.Symbol]
		futureOption, hasFutureOption := futureOptionMap[pos.Symbol]

		var delta, theta float64
		var dte int
		var optionType string
		var markPrice float64
		var expirationDate string
		var strikePrice float64

		if hasQuote {
			delta = parseFloat(quote.Delta)
			theta = parseFloat(quote.Theta)
			markPrice = parseFloat(quote.Mark)
		}

		if hasFutureOption {
			dte = futureOption.DaysToExpiration
			optionType = futureOption.OptionType
			expirationDate = futureOption.ExpirationDate
			strikePrice = parseFloat(futureOption.StrikePrice)
		}

		if expirationDate == "" {
			expirationDate = "9999-12-31" // Put positions without expiration date at the end
		}

		quantity := parseQuantity(pos.Quantity)
		isShort := strings.ToUpper(pos.QuantityDirection) == "SHORT"
		isLong := !isShort

		// Calculate effective theta
		effTheta := effectiveTheta(theta, markPrice, dte, isLong)

		// Get SPY-beta conversion factor from underlying future
		spyBetaFactor := 10.0 // Default fallback
		if hasFutureOption && futureOption.UnderlyingSymbol != "" {
			if factor, exists := spyBetaFactorMap[futureOption.UnderlyingSymbol]; exists {
				spyBetaFactor = factor
			}
		}

		// Calculate position Greeks
		// Note: For /MES futures options, the Position.Multiplier from API is 5
		// (since /MES contract multiplier is 5 - each point = $5)
		// Theta is in dollars per day and REQUIRES multiplier for total dollar impact
		// Delta: The website shows "SPY-beta" which is SPY-equivalent delta
		// We get the conversion factor from the underlying future's ETF equivalent
		multiplier := float64(pos.Multiplier)
		directionMultiplier := 1.0
		if isShort {
			directionMultiplier = -1.0
		}
		// SPY-beta (SPY-equivalent delta): delta × quantity × spyBetaFactor × direction
		// The spyBetaFactor comes from the underlying future's ETF equivalent (e.g., 10 for /MES → SPY)
		positionDelta := delta * quantity * spyBetaFactor * directionMultiplier
		// Theta still uses the contract multiplier for dollar values
		positionTheta := theta * quantity * multiplier * directionMultiplier
		positionEffectiveTheta := effTheta * quantity * multiplier * directionMultiplier

		netDelta += positionDelta
		netTheta += positionTheta
		netEffectiveTheta += positionEffectiveTheta

		// Detect option type - check option type (case-insensitive) or parse from symbol
		isPut := isPutOption(optionType, pos.Symbol)
		if isPut && optionType == "" {
			optionType = "Put" // Set for consistency
		}

		isCall := false
		if !isPut {
			optionTypeUpper := strings.ToUpper(optionType)
			isCall = optionTypeUpper == "CALL" || optionTypeUpper == "C"
			if !isCall && pos.Symbol != "" {
				// Check symbol for C followed by digit
				symbolUpper := strings.ToUpper(pos.Symbol)
				for i := 0; i < len(symbolUpper)-1; i++ {
					if symbolUpper[i] == 'C' && i+1 < len(symbolUpper) {
						if symbolUpper[i+1] >= '0' && symbolUpper[i+1] <= '9' {
							isCall = true
							optionType = "Call"
							break
						}
					}
				}
			}
		}

		pg := positionWithGreeks{
			Position:         pos,
			Delta:            delta,
			Theta:            theta,
			Quantity:         quantity,
			ExpirationDate:   expirationDate,
			DaysToExpiration: dte,
			IsShort:          isShort,
			IsLong:           isLong,
			OptionType:       optionType,
			MarkPrice:        markPrice,
			EffectiveTheta:   effTheta,
			StrikePrice:      strikePrice,
			SpyBetaFactor:    spyBetaFactor,
		}

		positionsWithGreeks = append(positionsWithGreeks, pg)

		// Group by expiration
		if _, exists := expirationGroups[expirationDate]; !exists {
			expirationGroups[expirationDate] = &expirationGroup{
				ExpirationDate: expirationDate,
				Positions:      make([]positionWithGreeks, 0),
			}
		}
		expirationGroups[expirationDate].Positions = append(expirationGroups[expirationDate].Positions, pg)

		// Count puts and calls
		if isPut {
			if isShort {
				expirationGroups[expirationDate].ShortPuts += int(quantity)
			} else {
				expirationGroups[expirationDate].LongPuts += int(quantity)
			}
		} else if isCall {
			if isShort {
				expirationGroups[expirationDate].ShortCalls += int(quantity)
			} else {
				expirationGroups[expirationDate].LongCalls += int(quantity)
			}
		}
	}

	// Sort positions by expiration date
	sort.Slice(positionsWithGreeks, func(i, j int) bool {
		return positionsWithGreeks[i].ExpirationDate < positionsWithGreeks[j].ExpirationDate
	})

	// Calculate rule compliance metrics
	var netLiq float64
	if balancesErr == nil {
		netLiq = balancesResponse.Data.NetLiquidatingValue
	} else {
		netLiq = 0
	}

	netLiqInThousands := netLiq / 1000.0
	var thetaPer1K float64
	if netLiqInThousands > 0 {
		thetaPer1K = netEffectiveTheta / netLiqInThousands
	}

	// Count short puts in 0-21 DTE buckets
	shortPuts0to21 := 0
	for _, pg := range positionsWithGreeks {
		if pg.IsShort && pg.DaysToExpiration <= 21 {
			if isPutOption(pg.OptionType, pg.Position.Symbol) {
				shortPuts0to21 += int(pg.Quantity)
			}
		}
	}

	var shortPutsPer1K float64
	if netLiqInThousands > 0 {
		shortPutsPer1K = float64(shortPuts0to21) / netLiqInThousands
	}

	// Check per-expiration short/long put balance
	var violations []string
	for expDate, group := range expirationGroups {
		if expDate == "9999-12-31" {
			continue
		}
		if group.ShortPuts > group.LongPuts {
			violations = append(violations, fmt.Sprintf("  ⚠ %s: %d short puts > %d long puts", expDate, group.ShortPuts, group.LongPuts))
		}
	}

	// Check for 0-DTE short puts
	var zeroDTEShortPuts []string
	for _, pg := range positionsWithGreeks {
		if pg.IsShort && pg.DaysToExpiration == 0 {
			zeroDTEShortPuts = append(zeroDTEShortPuts, pg.Position.Symbol)
		}
	}

	// Build Rule Compliance Summary (for both console and Discord)
	var ruleComplianceBuilder strings.Builder
	fmt.Println()
	fmt.Println("Rule Compliance Summary:")
	fmt.Println(strings.Repeat("=", 70))
	ruleComplianceBuilder.WriteString("Rule Compliance Summary:\n")
	ruleComplianceBuilder.WriteString(strings.Repeat("=", 70) + "\n")

	// Net Theta per $1K
	thetaStatus := "✓"
	thetaColor := ColorBrightGreen
	if netLiqInThousands > 0 && (thetaPer1K < 8 || thetaPer1K > 15) {
		thetaStatus = "⚠"
		thetaColor = ColorOrange
	}
	if netLiqInThousands > 0 {
		line := fmt.Sprintf("%s Net Theta per $1K: %.2f (target: 8-15)\n", thetaStatus, thetaPer1K)
		fmt.Printf("%s%s%s Net Theta per $1K: %.2f (target: 8-15)\n", thetaColor, thetaStatus, ColorReset, thetaPer1K)
		ruleComplianceBuilder.WriteString(line)
	} else {
		line := "? Net Theta per $1K: N/A (balance data unavailable)\n"
		fmt.Printf("? Net Theta per $1K: N/A (balance data unavailable)\n")
		ruleComplianceBuilder.WriteString(line)
	}

	// Short puts in 0-21 DTE
	shortPutsStatus := "✓"
	shortPutsColor := ColorBrightGreen
	if netLiqInThousands > 0 && (shortPutsPer1K < 1.0 || shortPutsPer1K > 2.0) {
		shortPutsStatus = "⚠"
		shortPutsColor = ColorOrange
	}
	if netLiqInThousands > 0 {
		line := fmt.Sprintf("%s Short Puts (0-21 DTE): %d (%.2f per $1K, target: 1-2 per $1K)\n",
			shortPutsStatus, shortPuts0to21, shortPutsPer1K)
		fmt.Printf("%s%s%s Short Puts (0-21 DTE): %d (%.2f per $1K, target: 1-2 per $1K)\n",
			shortPutsColor, shortPutsStatus, ColorReset, shortPuts0to21, shortPutsPer1K)
		ruleComplianceBuilder.WriteString(line)
	} else {
		line := fmt.Sprintf("? Short Puts (0-21 DTE): %d (balance data unavailable)\n", shortPuts0to21)
		fmt.Printf("? Short Puts (0-21 DTE): %d (balance data unavailable)\n", shortPuts0to21)
		ruleComplianceBuilder.WriteString(line)
	}

	// Short/Long Put Balance
	if len(violations) > 0 {
		fmt.Printf("%s⚠%s Short/Long Put Balance Violations:\n", ColorOrange, ColorReset)
		ruleComplianceBuilder.WriteString("⚠ Short/Long Put Balance Violations:\n")
		for _, v := range violations {
			fmt.Println(v)
			ruleComplianceBuilder.WriteString(v + "\n")
		}
	} else {
		line := "✓ All expirations: Short puts ≤ Long puts\n"
		fmt.Printf("%s✓%s All expirations: Short puts ≤ Long puts\n", ColorBrightGreen, ColorReset)
		ruleComplianceBuilder.WriteString(line)
	}

	// Net Theta Positive
	if netEffectiveTheta > 0 {
		line := "✓ Net Theta: Positive\n"
		fmt.Printf("%s✓%s Net Theta: Positive\n", ColorBrightGreen, ColorReset)
		ruleComplianceBuilder.WriteString(line)
	} else {
		line := "⚠ Net Theta: NEGATIVE (violates rule!)\n"
		fmt.Printf("%s⚠%s Net Theta: NEGATIVE (violates rule!)\n", ColorBrightRed, ColorReset)
		ruleComplianceBuilder.WriteString(line)
	}

	// 0-DTE Short Put Warning (only after 2:30 PM)
	now := time.Now()
	cutoffTime := time.Date(now.Year(), now.Month(), now.Day(), 14, 30, 0, 0, now.Location())
	isAfterCutoff := now.After(cutoffTime)

	if len(zeroDTEShortPuts) > 0 {
		if isAfterCutoff {
			line := fmt.Sprintf("⚠ 0-DTE Short Puts Found: %d positions need management (after 2:30 PM)\n", len(zeroDTEShortPuts))
			fmt.Printf("%s⚠%s 0-DTE Short Puts Found: %d positions need management (after 2:30 PM)\n", ColorOrange, ColorReset, len(zeroDTEShortPuts))
			ruleComplianceBuilder.WriteString(line)
			for _, symbol := range zeroDTEShortPuts {
				line := fmt.Sprintf("    - %s\n", symbol)
				fmt.Printf("    - %s\n", symbol)
				ruleComplianceBuilder.WriteString(line)
			}
		} else {
			line := "✓ No 0-DTE short puts (before 2:30 PM cutoff)\n"
			fmt.Printf("%s✓%s No 0-DTE short puts (before 2:30 PM cutoff)\n", ColorBrightGreen, ColorReset)
			ruleComplianceBuilder.WriteString(line)
		}
	} else {
		line := "✓ No 0-DTE short puts\n"
		fmt.Printf("%s✓%s No 0-DTE short puts\n", ColorBrightGreen, ColorReset)
		ruleComplianceBuilder.WriteString(line)
	}

	fmt.Println(strings.Repeat("=", 70))
	fmt.Println()
	ruleComplianceBuilder.WriteString(strings.Repeat("=", 70) + "\n")

	// Build positions table (for both console and Discord)
	var positionsBuilder strings.Builder
	fmt.Printf("Futures Options Positions (%d):\n", len(futuresOptionsPositions))
	fmt.Println(strings.Repeat("-", 105))
	positionsBuilder.WriteString(fmt.Sprintf("Futures Options Positions (%d):\n", len(futuresOptionsPositions)))
	positionsBuilder.WriteString(strings.Repeat("-", 105) + "\n")

	// Enhanced header with DTE column
	header := fmt.Sprintf("%-12s %-4s %-3s %-15s %-10s %-11s %-12s %-12s %-15s\n",
		"Expiration",
		"DTE",
		"P/C",
		"Underlying",
		"Strike",
		"Quantity",
		"Pos Delta",
		"Pos Theta",
		"Price",
	)
	fmt.Print(header)
	fmt.Println(strings.Repeat("-", 105))
	positionsBuilder.WriteString(header)
	positionsBuilder.WriteString(strings.Repeat("-", 105) + "\n")

	// Group and print by expiration
	var sortedExpirations []string
	for exp := range expirationGroups {
		if exp != "9999-12-31" {
			sortedExpirations = append(sortedExpirations, exp)
		}
	}
	sort.Strings(sortedExpirations)

	// Add unknown expiration at the end if it exists
	if _, exists := expirationGroups["9999-12-31"]; exists {
		sortedExpirations = append(sortedExpirations, "9999-12-31")
	}

	for _, expDate := range sortedExpirations {
		group := expirationGroups[expDate]
		sort.Slice(group.Positions, func(i, j int) bool {
			return group.Positions[i].Position.Symbol < group.Positions[j].Position.Symbol
		})

		for _, pg := range group.Positions {
			// Calculate position Greeks
			directionMultiplier := 1.0
			if pg.IsShort {
				directionMultiplier = -1.0
			}
			// SPY-beta (SPY-equivalent delta): use spyBetaFactor from underlying future
			positionDelta := pg.Delta * pg.Quantity * pg.SpyBetaFactor * directionMultiplier
			// Theta uses contract multiplier for dollar values
			positionTheta := pg.EffectiveTheta * pg.Quantity * float64(pg.Position.Multiplier) * directionMultiplier

			positionDeltaStr := fmt.Sprintf("%.2f", positionDelta)
			positionThetaStr := fmt.Sprintf("%.2f", positionTheta)
			if pg.Delta == 0 && pg.Theta == 0 {
				positionDeltaStr = "N/A"
				positionThetaStr = "N/A"
			}

			// Color expiration date by bucket
			bucketColor := getBucketColor(pg.DaysToExpiration)
			expirationDisplay := pg.ExpirationDate
			if expirationDisplay == "9999-12-31" {
				expirationDisplay = "N/A"
			}

			// Format quantity
			var quantityStr string
			if pg.IsShort {
				quantityStr = fmt.Sprintf("%.0f", -pg.Quantity)
			} else {
				quantityStr = fmt.Sprintf(" %.0f", pg.Quantity)
			}

			// Color price for short puts in 0-7 DTE
			priceColor := getPriceColor(pg.MarkPrice, pg.DaysToExpiration, pg.IsShort)
			priceStr := fmt.Sprintf("%.2f", pg.MarkPrice)

			// DTE display
			dteStr := fmt.Sprintf("%d", pg.DaysToExpiration)

			// P/C indicator
			pcIndicator := "?"
			isPut := isPutOption(pg.OptionType, pg.Position.Symbol)
			if isPut {
				pcIndicator = "P"
			} else {
				optionTypeUpper := strings.ToUpper(pg.OptionType)
				if optionTypeUpper == "CALL" || optionTypeUpper == "C" {
					pcIndicator = "C"
				}
			}

			// Color delta for short puts in < 8 DTE
			deltaColor := getDeltaColor(pg.Delta, pg.DaysToExpiration, pg.IsShort, isPut)

			// Format strike price
			strikeStr := fmt.Sprintf("%.2f", pg.StrikePrice)
			if pg.StrikePrice == 0 {
				strikeStr = "N/A"
			}

			// Console output with colors
			fmt.Printf("%s%-12s%s %-4s %-3s %-15s %-10s %-11s %s%-12s%s %-12s %s%-15s%s\n",
				bucketColor, expirationDisplay, ColorReset,
				dteStr,
				pcIndicator,
				pg.Position.UnderlyingSymbol,
				strikeStr,
				quantityStr,
				deltaColor, positionDeltaStr, ColorReset,
				positionThetaStr,
				priceColor, priceStr, ColorReset,
			)

			// Discord output without colors
			row := fmt.Sprintf("%-12s %-4s %-3s %-15s %-10s %-11s %-12s %-12s %-15s\n",
				expirationDisplay,
				dteStr,
				pcIndicator,
				pg.Position.UnderlyingSymbol,
				strikeStr,
				quantityStr,
				positionDeltaStr,
				positionThetaStr,
				priceStr,
			)
			positionsBuilder.WriteString(row)
		}

		// Print expiration separator
		separator := strings.Repeat("-", 105) + "\n"
		fmt.Printf("%s%s%s\n", ColorReset, strings.Repeat("-", 105), ColorReset)
		positionsBuilder.WriteString(separator)
	}

	// Build net Greeks summary (for both console and Discord)
	var netGreeksBuilder strings.Builder
	fmt.Println()
	fmt.Println("Net Greeks Summary:")
	fmt.Println(strings.Repeat("-", 50))
	netGreeksBuilder.WriteString("Net Greeks Summary:\n")
	netGreeksBuilder.WriteString(strings.Repeat("-", 50) + "\n")

	netDeltaLine := fmt.Sprintf("%-25s %12.4f\n", "Net Delta:", netDelta)
	netThetaBrokerLine := fmt.Sprintf("%-25s %12.4f\n", "Net Theta (Broker):", netTheta)
	netThetaEffectiveLine := fmt.Sprintf("%-25s %12.4f\n", "Net Theta (Effective):", netEffectiveTheta)

	fmt.Print(netDeltaLine)
	fmt.Print(netThetaBrokerLine)
	fmt.Print(netThetaEffectiveLine)
	fmt.Println(strings.Repeat("-", 50))

	netGreeksBuilder.WriteString(netDeltaLine)
	netGreeksBuilder.WriteString(netThetaBrokerLine)
	netGreeksBuilder.WriteString(netThetaEffectiveLine)
	netGreeksBuilder.WriteString(strings.Repeat("-", 50) + "\n")

	// Build account balance summary (for both console and Discord)
	var accountBalanceBuilder strings.Builder
	if balancesErr == nil {
		fmt.Println()
		fmt.Println("Account Balance Summary:")
		fmt.Println(strings.Repeat("-", 50))
		accountBalanceBuilder.WriteString("Account Balance Summary:\n")
		accountBalanceBuilder.WriteString(strings.Repeat("-", 50) + "\n")

		netLiqLine := fmt.Sprintf("%-25s $%15.2f\n", "Net Liquidating Value:", balancesResponse.Data.NetLiquidatingValue)
		optionsBPLine := fmt.Sprintf("%-25s $%15.2f\n", "Options Buying Power:", balancesResponse.Data.DerivativeBuyingPower)

		fmt.Print(netLiqLine)
		fmt.Print(optionsBPLine)
		fmt.Println(strings.Repeat("-", 50))

		accountBalanceBuilder.WriteString(netLiqLine)
		accountBalanceBuilder.WriteString(optionsBPLine)
		accountBalanceBuilder.WriteString(strings.Repeat("-", 50) + "\n")
	}

	// Send to Discord if webhook URL is provided
	if *discordWebhookURL != "" {
		fmt.Println()
		fmt.Printf("Generating report image for Discord...\n")

		// Build the full report text (we'll capture what was printed)
		var fullReport strings.Builder
		fullReport.WriteString("Futures Options Positions Report\n")
		fullReport.WriteString("==================================================\n\n")
		fullReport.WriteString(ruleComplianceBuilder.String())
		fullReport.WriteString("\n")
		fullReport.WriteString(positionsBuilder.String())
		fullReport.WriteString("\n")
		fullReport.WriteString(netGreeksBuilder.String())
		fullReport.WriteString("\n")
		if accountBalanceBuilder.Len() > 0 {
			fullReport.WriteString(accountBalanceBuilder.String())
		}

		// Render as image
		imageData, err := renderReportAsImage(fullReport.String())
		if err != nil {
			log.Printf("Warning: Failed to render image: %v, falling back to text\n", err)
			// Fallback to text messages
			messages := buildDiscordMessage(
				ruleComplianceBuilder.String(),
				positionsBuilder.String(),
				netGreeksBuilder.String(),
				accountBalanceBuilder.String(),
			)
			for i, message := range messages {
				if err := sendToDiscordSingle(*discordWebhookURL, message); err != nil {
					log.Printf("Warning: Failed to send message %d/%d to Discord: %v\n", i+1, len(messages), err)
				}
				if i < len(messages)-1 {
					time.Sleep(500 * time.Millisecond)
				}
			}
		} else {
			// Send image
			if err := sendImageToDiscord(*discordWebhookURL, imageData, "positions_report.png"); err != nil {
				log.Printf("Warning: Failed to send image to Discord: %v\n", err)
			} else {
				fmt.Printf("✓ Successfully sent report image to Discord\n")
			}
		}
	}
}
