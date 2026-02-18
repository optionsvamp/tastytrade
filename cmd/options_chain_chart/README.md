# Options Chain Chart Generator

This application reads options chain data from a CSV file (exported by `options_chain_dump`) and generates bar charts showing various fields (Open Interest, Volume, Mid Price, Close Price) for calls and puts at each strike price and expiration date.

## Features

- Reads options chain data from CSV files (no API calls required, except for current price lookup in vertical mode)
- Generates bar charts with:
  - **Green bars** for Call options
  - **Red bars** for Put options
- Groups data by expiration date and strike price
- Creates separate chart files for each expiration, or combines all expirations into a single chart
- Supports plotting multiple fields: Open Interest, Volume, Mid Price, Close Price

## Requirements

- Go 1.22 or later
- CSV file exported by `options_chain_dump`
- `gonum.org/v1/plot` library (automatically installed via `go mod tidy`)

## Usage

1. First, export your options chain data using `options_chain_dump`:
   ```bash
   go run ./cmd/options_chain_dump/main.go -symbol SPX -start-date 2026-01-12 -end-date 2026-01-12
   ```

2. Build the application:
   ```bash
   go build -o options_chain_chart ./cmd/options_chain_chart
   ```

3. Run the application with a CSV file:
   ```bash
   ./options_chain_chart -csv spx_options_2026-01-12.csv
   ```

   For a vertical plot (puts on left, calls on right):
   ```bash
   ./options_chain_chart -csv spx_options_2026-01-12.csv -vertical
   ```

   To combine all expirations into a single chart:
   ```bash
   ./options_chain_chart -csv spx_options_all_expirations_2026-01-10.csv -combined
   ./options_chain_chart -csv spx_options_all_expirations_2026-01-10.csv -combined -vertical
   ```

   To plot different fields (volume, mid price, close price, dealer gamma):
   ```bash
   ./options_chain_chart -csv spx_options_2026-01-12.csv -field volume
   ./options_chain_chart -csv spx_options_2026-01-12.csv -field mid
   ./options_chain_chart -csv spx_options_2026-01-12.csv -field close
   ./options_chain_chart -csv spx_options_2026-01-12.csv -field dealer-gamma
   ./options_chain_chart -csv spx_options_2026-01-12.csv -field volume -vertical -combined
   ```

   Or run directly:
   ```bash
   go run ./cmd/options_chain_chart/main.go -csv spx_options_2026-01-12.csv
   go run ./cmd/options_chain_chart/main.go -csv spx_options_2026-01-12.csv -vertical
   go run ./cmd/options_chain_chart/main.go -csv spx_options_all_expirations_2026-01-10.csv -combined
   go run ./cmd/options_chain_chart/main.go -csv spx_options_2026-01-12.csv -field volume
   ```

## Command-line Arguments

- `-csv`: Path to the CSV file exported by `options_chain_dump` (required)
- `-vertical`: Render vertical plot with puts on left and calls on right (default: false)
- `-combined`: Combine all expirations into a single chart (default: false, creates one chart per expiration)
- `-field`: Field to plot: `oi` (Open Interest), `volume`, `mid`, `close`, or `dealer-gamma` (default: `oi`)

## Output

The application generates PNG chart files:

**Per-expiration mode (default):**
- Creates one chart file per expiration date
- Horizontal plot: `oi_chart_YYYY-MM-DD.png`
- Vertical plot: `oi_chart_vertical_YYYY-MM-DD.png`

**Combined mode (`-combined` flag):**
- Creates a single chart with all expirations combined (values summed across all expirations for each strike)
- Horizontal plot: `oi_chart_All Expirations.png`
- Vertical plot: `oi_chart_vertical_All Expirations.png`

**Chart details:**
- **Horizontal plot (default):**
  - X-axis: Strike prices
  - Y-axis: Selected field (Open Interest, Volume, Mid Price, or Close Price)
  - Green bars: Call option values
  - Red bars: Put option values

- **Vertical plot (`-vertical` flag):**
  - Y-axis: Strike prices
  - X-axis: Selected field (centered at 0)
  - Green bars: Call option values (extending right)
  - Red bars: Put option values (extending left)
  - Blue dashed line: Current underlying price (if available and `TT_USER`/`TT_PASSWORD` are set)

## Notes

- The CSV file must contain `ExpirationDate`, `StrikePrice`, `OptionType`, and the selected field column (e.g., `OpenInterest`, `Volume`, `Mid`, `Close`)
- For `dealer-gamma` field, the CSV must also contain `OpenInterest`, `ImpliedVolatility`, and `DaysToExpiration` columns
- Charts are saved in the current working directory
- Strikes with zero values for both calls and puts are filtered out
- When using `-combined`, values are summed across all expirations for each unique strike price
- For `dealer-gamma` and vertical plots, the current underlying price is fetched via API if `TT_USER` and `TT_PASSWORD` environment variables are set
- The `-field` flag accepts: `oi` (Open Interest, default), `volume`, `mid`, `close`, or `dealer-gamma`
- **Dealer Gamma**: A derived field that calculates the net gamma exposure dealers must hedge. Uses Black-Scholes gamma calculation with implied volatility from the CSV. Assumes dealers are short options (standard market assumption). Formula: `-(gamma_call * OI_call + gamma_put * OI_put) * 100`
