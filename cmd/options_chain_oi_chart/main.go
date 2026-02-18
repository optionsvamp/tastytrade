package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"image/color"
	"log"
	"os"
	"sort"
	"strconv"

	"github.com/optionsvamp/tastytrade"
	"gonum.org/v1/plot"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/plotutil"
	"gonum.org/v1/plot/vg"
	"gonum.org/v1/plot/vg/draw"
)

// StrikeData holds OI data for a single strike price
type StrikeData struct {
	Strike     float64
	CallOI     float64
	PutOI      float64
	Expiration string
}

func main() {
	// Parse command-line flags
	csvFile := flag.String("csv", "", "Path to CSV file exported by options_chain_dump (required)")
	vertical := flag.Bool("vertical", false, "Render vertical plot with puts on left and calls on right")
	combined := flag.Bool("combined", false, "Combine all expirations into a single chart (default: false, creates one chart per expiration)")
	field := flag.String("field", "oi", "Field to plot: 'oi' (Open Interest), 'volume', 'mid', or 'close' (default: 'oi')")
	flag.Parse()

	// Validate field selection
	validFields := map[string]string{
		"oi":     "OpenInterest",
		"volume": "Volume",
		"mid":    "Mid",
		"close":  "Close",
	}
	fieldColumn, ok := validFields[*field]
	if !ok {
		log.Fatalf("Error: Invalid field '%s'. Must be one of: oi, volume, mid, close", *field)
	}

	if *csvFile == "" {
		log.Fatal("Error: -csv flag is required. Specify the path to the CSV file.")
	}

	// Get field display name for titles
	fieldDisplayName := map[string]string{
		"oi":     "Open Interest",
		"volume": "Volume",
		"mid":    "Mid Price",
		"close":  "Close Price",
	}[*field]

	fmt.Printf("Options Chain %s Chart Generator\n", fieldDisplayName)
	fmt.Println("===========================================")
	fmt.Println()

	// Open CSV file
	file, err := os.Open(*csvFile)
	if err != nil {
		log.Fatalf("Error opening CSV file: %v", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		log.Fatalf("Error reading CSV file: %v", err)
	}

	if len(records) < 2 {
		log.Fatal("Error: CSV file must have at least a header and one data row")
	}

	// Parse header to find column indices
	header := records[0]
	expirationDateIdx := -1
	strikePriceIdx := -1
	optionTypeIdx := -1
	fieldIdx := -1
	underlyingSymbolIdx := -1

	for i, col := range header {
		switch col {
		case "ExpirationDate":
			expirationDateIdx = i
		case "StrikePrice":
			strikePriceIdx = i
		case "OptionType":
			optionTypeIdx = i
		case fieldColumn:
			fieldIdx = i
		case "UnderlyingSymbol":
			underlyingSymbolIdx = i
		}
	}

	if expirationDateIdx == -1 || strikePriceIdx == -1 || optionTypeIdx == -1 || fieldIdx == -1 {
		log.Fatalf("Error: CSV file must contain ExpirationDate, StrikePrice, OptionType, and %s columns", fieldColumn)
	}

	// Get underlying symbol from first data row (if available)
	var underlyingSymbol string
	var currentPrice float64
	if *vertical && underlyingSymbolIdx != -1 && len(records) > 1 {
		underlyingSymbol = records[1][underlyingSymbolIdx]
		if underlyingSymbol != "" {
			fmt.Printf("Fetching current price for %s...\n", underlyingSymbol)

			// Get credentials from environment
			username := os.Getenv("TT_USER")
			password := os.Getenv("TT_PASSWORD")

			if username != "" && password != "" {
				// Initialize API client
				api := tastytrade.NewTastytradeAPI()

				// Authenticate
				err := api.Authenticate(username, password)
				if err != nil {
					log.Printf("Warning: Failed to authenticate for price lookup: %v\n", err)
				} else {
					// Fetch quote - try as index first, then equity
					quotes, err := api.GetQuotesByType(&tastytrade.QuoteQueryParams{
						Index: []string{underlyingSymbol},
					})
					if err != nil || len(quotes.Data.Items) == 0 {
						// Try as equity
						quotes, err = api.GetQuotesByType(&tastytrade.QuoteQueryParams{
							Equity: []string{underlyingSymbol},
						})
					}

					if err == nil && len(quotes.Data.Items) > 0 {
						quote := quotes.Data.Items[0]
						// Try Mark first, then Last, then Mid
						priceStr := quote.Mark
						if priceStr == "" {
							priceStr = quote.Last
						}
						if priceStr == "" {
							priceStr = quote.Mid
						}
						if priceStr != "" {
							currentPrice, err = strconv.ParseFloat(priceStr, 64)
							if err == nil {
								fmt.Printf("✓ Current %s price: %.2f\n", underlyingSymbol, currentPrice)
							}
						}
					}
				}
			} else {
				log.Printf("Warning: TT_USER and TT_PASSWORD not set, skipping current price lookup\n")
			}
			fmt.Println()
		}
	}

	fmt.Printf("Reading CSV file: %s\n", *csvFile)
	fmt.Printf("✓ Found %d option contracts\n\n", len(records)-1)

	// Group options by expiration and strike
	expirationMap := make(map[string]map[float64]*StrikeData)

	// Process data rows
	for i := 1; i < len(records); i++ {
		row := records[i]
		if len(row) <= max(expirationDateIdx, strikePriceIdx, optionTypeIdx, fieldIdx) {
			continue // Skip malformed rows
		}

		// Parse strike price
		strike, err := strconv.ParseFloat(row[strikePriceIdx], 64)
		if err != nil {
			continue
		}

		expiration := row[expirationDateIdx]
		optionType := row[optionTypeIdx]

		// Initialize expiration map if needed
		if expirationMap[expiration] == nil {
			expirationMap[expiration] = make(map[float64]*StrikeData)
		}

		// Get or create strike data
		strikeData, exists := expirationMap[expiration][strike]
		if !exists {
			strikeData = &StrikeData{
				Strike:     strike,
				Expiration: expiration,
			}
			expirationMap[expiration][strike] = strikeData
		}

		// Parse field value
		var value float64
		if row[fieldIdx] != "" {
			value, _ = strconv.ParseFloat(row[fieldIdx], 64)
		}

		// Assign value based on option type
		if optionType == "C" {
			strikeData.CallOI = value
		} else if optionType == "P" {
			strikeData.PutOI = value
		}
	}

	// Sort expirations
	expirations := make([]string, 0, len(expirationMap))
	for exp := range expirationMap {
		expirations = append(expirations, exp)
	}
	sort.Strings(expirations)

	// Create chart(s)
	fmt.Println("Generating charts...")
	chartsCreated := 0

	if *combined {
		// Combine all expirations into a single chart
		// Collect all unique strikes and sum OI across all expirations
		combinedStrikes := make(map[float64]*StrikeData)
		for _, expiration := range expirations {
			for strike, sd := range expirationMap[expiration] {
				if combinedStrikes[strike] == nil {
					combinedStrikes[strike] = &StrikeData{
						Strike:     strike,
						CallOI:     0,
						PutOI:      0,
						Expiration: "All Expirations",
					}
				}
				combinedStrikes[strike].CallOI += sd.CallOI
				combinedStrikes[strike].PutOI += sd.PutOI
			}
		}

		// Convert map to slice and sort by strike
		strikes := make([]*StrikeData, 0, len(combinedStrikes))
		for _, sd := range combinedStrikes {
			strikes = append(strikes, sd)
		}
		sort.Slice(strikes, func(i, j int) bool {
			return strikes[i].Strike < strikes[j].Strike
		})

		// Filter out strikes with zero OI for both calls and puts
		filteredStrikes := make([]*StrikeData, 0)
		for _, sd := range strikes {
			if sd.CallOI > 0 || sd.PutOI > 0 {
				filteredStrikes = append(filteredStrikes, sd)
			}
		}

		if len(filteredStrikes) == 0 {
			log.Fatal("Error: No OI data found across all expirations")
		}

		// Create single combined chart
		createChart(filteredStrikes, "All Expirations", *vertical, underlyingSymbol, currentPrice, fieldDisplayName, &chartsCreated)
	} else {
		// Create chart for each expiration (existing behavior)
		for _, expiration := range expirations {
			// Convert map to slice and sort by strike
			strikes := make([]*StrikeData, 0, len(expirationMap[expiration]))
			for _, sd := range expirationMap[expiration] {
				strikes = append(strikes, sd)
			}
			sort.Slice(strikes, func(i, j int) bool {
				return strikes[i].Strike < strikes[j].Strike
			})

			// Filter out strikes with zero value for both calls and puts
			filteredStrikes := make([]*StrikeData, 0)
			for _, sd := range strikes {
				if sd.CallOI > 0 || sd.PutOI > 0 {
					filteredStrikes = append(filteredStrikes, sd)
				}
			}

			if len(filteredStrikes) == 0 {
				fmt.Printf("  Skipping %s - no data\n", expiration)
				continue
			}

			// Create chart for this expiration
			createChart(filteredStrikes, expiration, *vertical, underlyingSymbol, currentPrice, fieldDisplayName, &chartsCreated)
		}
	}

	fmt.Printf("\n✓ Chart generation complete! Created %d charts.\n", chartsCreated)
}

// createChart creates a single chart from the provided strike data
func createChart(filteredStrikes []*StrikeData, expiration string, vertical bool, underlyingSymbol string, currentPrice float64, fieldDisplayName string, chartsCreated *int) {
	// Prepare data
	callValues := make(plotter.Values, 0, len(filteredStrikes))
	putValues := make(plotter.Values, 0, len(filteredStrikes))
	strikeLabels := make([]string, 0, len(filteredStrikes))

	// Calculate label interval to show max ~25 labels
	labelInterval := 1
	if len(filteredStrikes) > 25 {
		labelInterval = len(filteredStrikes) / 25
		if labelInterval < 1 {
			labelInterval = 1
		}
	}

	for i, sd := range filteredStrikes {
		callValues = append(callValues, sd.CallOI)
		putValues = append(putValues, sd.PutOI)
		// Only show label for every Nth strike to avoid overlap
		if i%labelInterval == 0 || i == len(filteredStrikes)-1 {
			strikeLabels = append(strikeLabels, fmt.Sprintf("%.0f   ", sd.Strike)) // 3 spaces at end to push away from axis
		} else {
			strikeLabels = append(strikeLabels, "")
		}
	}

	var filename string
	if vertical {
		// VERTICAL PLOT: Strike prices on Y-axis, field value on X-axis (centered)
		p := plot.New()
		p.Title.Text = fmt.Sprintf("%s - Expiration: %s", fieldDisplayName, expiration)
		p.X.Label.Text = fieldDisplayName
		p.Y.Label.Text = "Strike Price"

		// Find max value to set proper scale
		maxValue := 0.0
		for _, v := range callValues {
			if v > maxValue {
				maxValue = v
			}
		}
		for _, v := range putValues {
			if v > maxValue {
				maxValue = v
			}
		}
		if maxValue == 0 {
			maxValue = 1000 // Default scale
		}

		// Create horizontal bar charts
		// Calls extend right (positive), puts extend left (negative)
		putValuesNeg := make(plotter.Values, len(putValues))
		for i, v := range putValues {
			putValuesNeg[i] = -v // Negative for left side
		}

		callBars := &HorizontalBarChart{
			Values: callValues,
			Width:  0.8,               // Bar width in Y-axis units
			Color:  plotutil.Color(1), // Green
			Offset: 0.1,               // Small offset to separate calls and puts
		}

		putBars := &HorizontalBarChart{
			Values: putValuesNeg,
			Width:  0.8,               // Bar width in Y-axis units
			Color:  plotutil.Color(0), // Red
			Offset: -0.1,              // Small offset to separate calls and puts
		}

		p.Add(callBars, putBars)
		p.Legend.Add("Calls", callBars)
		p.Legend.Add("Puts", putBars)
		p.Legend.Top = true

		// Set Y axis to show strike prices (vertical axis) - use numeric indices
		p.Y.Min = -0.5
		p.Y.Max = float64(len(filteredStrikes)) - 0.5
		// Set Y tick labels manually
		ticks := make([]plot.Tick, 0)
		for i, label := range strikeLabels {
			if label != "" {
				ticks = append(ticks, plot.Tick{Value: float64(i), Label: label})
			}
		}
		p.Y.Tick.Marker = plot.ConstantTicks(ticks)
		p.Y.Tick.Length = vg.Points(4)
		p.Y.Label.Padding = vg.Points(10)

		// X-axis centered at 0 for vertical plot
		p.X.Min = -maxValue * 1.1 // 10% padding
		p.X.Max = maxValue * 1.1

		// Add horizontal dashed line at current price (if available)
		if currentPrice > 0 {
			// Find the Y position (strike index) for the current price
			var priceYPos float64 = -1
			for i, sd := range filteredStrikes {
				if sd.Strike == currentPrice {
					priceYPos = float64(i)
					break
				} else if i > 0 && filteredStrikes[i-1].Strike < currentPrice && sd.Strike > currentPrice {
					// Interpolate between strikes
					prevStrike := filteredStrikes[i-1].Strike
					prevIdx := float64(i - 1)
					currIdx := float64(i)
					priceYPos = prevIdx + (currentPrice-prevStrike)/(sd.Strike-prevStrike)*(currIdx-prevIdx)
					break
				}
			}

			// Also check if price is before first strike or after last strike
			if priceYPos < 0 && len(filteredStrikes) > 0 {
				if currentPrice < filteredStrikes[0].Strike {
					priceYPos = -0.5 // Below first strike
				} else if currentPrice > filteredStrikes[len(filteredStrikes)-1].Strike {
					priceYPos = float64(len(filteredStrikes)) - 0.5 // Above last strike
				}
			}

			if priceYPos >= -0.5 && priceYPos < float64(len(filteredStrikes)) {
				// Create horizontal line at current price
				line := plotter.NewFunction(func(x float64) float64 {
					return priceYPos
				})
				line.Color = color.RGBA{R: 0, G: 0, B: 255, A: 255} // Blue
				line.Width = vg.Points(2)
				line.Dashes = []vg.Length{vg.Points(5), vg.Points(5)} // Dashed line
				p.Add(line)
				p.Legend.Add(fmt.Sprintf("%s @ %.2f", underlyingSymbol, currentPrice), line)
			}
		}

		filename = fmt.Sprintf("oi_chart_vertical_%s.png", expiration)
		if err := p.Save(12*vg.Inch, 16*vg.Inch, filename); err != nil {
			log.Printf("Error saving plot: %v", err)
			return
		}
	} else {
		// HORIZONTAL PLOT: Strike prices on X-axis, field value on Y-axis
		p := plot.New()
		p.Title.Text = fmt.Sprintf("%s - Expiration: %s", fieldDisplayName, expiration)
		p.X.Label.Text = "Strike Price"
		p.Y.Label.Text = fieldDisplayName

		// Create bar charts
		callBars, err := plotter.NewBarChart(plotter.Values(callValues), vg.Points(5))
		if err != nil {
			log.Printf("Error creating call bars: %v", err)
			return
		}
		callBars.Color = plotutil.Color(1) // Green
		callBars.Offset = -vg.Points(2.5)

		putBars, err := plotter.NewBarChart(plotter.Values(putValues), vg.Points(5))
		if err != nil {
			log.Printf("Error creating put bars: %v", err)
			return
		}
		putBars.Color = plotutil.Color(0) // Red
		putBars.Offset = vg.Points(2.5)

		p.Add(callBars, putBars)
		p.Legend.Add("Calls", callBars)
		p.Legend.Add("Puts", putBars)
		p.Legend.Top = true

		// Set X axis to show strike prices
		p.NominalX(strikeLabels...)
		p.X.Tick.Label.Rotation = 0.785   // 45 degree rotation for readability
		p.X.Tick.Length = vg.Points(4)    // Shorter tick marks
		p.X.Label.Padding = vg.Points(10) // Add space between X-axis and its label

		filename = fmt.Sprintf("oi_chart_%s.png", expiration)
		if err := p.Save(16*vg.Inch, 9*vg.Inch, filename); err != nil {
			log.Printf("Error saving plot: %v", err)
			return
		}
	}

	fmt.Printf("✓ Created chart: %s (%d strikes)\n", filename, len(filteredStrikes))
	*chartsCreated++
}

func max(a, b, c, d int) int {
	max := a
	if b > max {
		max = b
	}
	if c > max {
		max = c
	}
	if d > max {
		max = d
	}
	return max
}

// HorizontalBarChart draws horizontal bars
type HorizontalBarChart struct {
	Values plotter.Values
	Width  float64 // Width in Y-axis units
	Color  color.Color
	Offset float64 // Offset in Y-axis units
}

// Plot implements the plot.Plotter interface
func (h *HorizontalBarChart) Plot(c draw.Canvas, p *plot.Plot) {
	trX, trY := p.Transforms(&c)

	halfWidth := h.Width / 2
	canvasHeight := float64(c.Max.Y - c.Min.Y)
	yRange := p.Y.Max - p.Y.Min
	widthInVG := vg.Length(halfWidth * canvasHeight / yRange)

	for i, v := range h.Values {
		y := float64(i) + h.Offset
		xStart := trX(0)
		xEnd := trX(v)
		yCenter := trY(y)
		yStart := yCenter - widthInVG
		yEnd := yCenter + widthInVG

		// Draw rectangle (horizontal bar)
		pts := []vg.Point{
			{X: xStart, Y: yStart},
			{X: xEnd, Y: yStart},
			{X: xEnd, Y: yEnd},
			{X: xStart, Y: yEnd},
		}
		poly := c.ClipPolygonY(pts)
		c.FillPolygon(h.Color, poly)
	}
}

// DataRange implements the plot.DataRange interface
func (h *HorizontalBarChart) DataRange() (xmin, xmax, ymin, ymax float64) {
	ymin = -0.5
	ymax = float64(len(h.Values)) - 0.5

	xmin = 0
	xmax = 0
	for _, v := range h.Values {
		if v < 0 && v < xmin {
			xmin = v
		}
		if v > 0 && v > xmax {
			xmax = v
		}
	}
	return
}

// Thumbnail implements the plot.Thumbnailer interface
func (h *HorizontalBarChart) Thumbnail(c *draw.Canvas) {
	pts := []vg.Point{
		{X: c.Min.X, Y: c.Min.Y},
		{X: c.Max.X, Y: c.Min.Y},
		{X: c.Max.X, Y: c.Max.Y},
		{X: c.Min.X, Y: c.Max.Y},
	}
	c.FillPolygon(h.Color, c.ClipPolygonY(pts))
}
