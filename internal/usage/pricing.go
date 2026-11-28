package usage

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed pricing.json
var builtin []byte

// Rates are US dollars per million tokens.
type Rates struct {
	Input        float64 `json:"input"`
	Output       float64 `json:"output"`
	CacheRead    float64 `json:"cache_read"`
	CacheWrite5m float64 `json:"cache_write_5m"`
	CacheWrite1h float64 `json:"cache_write_1h"`
}

// LongPrompt is a higher tier for requests with large prompts.
type LongPrompt struct {
	// OverTokens counts all input: uncached, cache reads and cache writes.
	OverTokens int64 `json:"over_tokens"`
	Rates
}

// Price is one model's entry, with where and when it was read.
type Price struct {
	Rates
	LongPrompt    *LongPrompt `json:"long_prompt,omitempty"`
	SourceURL     string      `json:"source_url"`
	EffectiveDate string      `json:"effective_date"`
}

// Table maps model IDs to prices.
type Table map[string]Price

// OverrideFile, under the data directory, adds or replaces models.
const OverrideFile = "pricing.json"

// LoadTable returns the built-in prices with the user's entries on top. With a
// broken override it returns the built-in table and the error.
func LoadTable(home string) (Table, error) {
	table, err := parseTable(builtin)
	if err != nil {
		return nil, fmt.Errorf("built-in prices: %w", err)
	}
	path := filepath.Join(home, OverrideFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return table, nil
	}
	if err != nil {
		return table, fmt.Errorf("read %s: %w", path, err)
	}
	mine, err := parseTable(data)
	if err != nil {
		return table, fmt.Errorf("%s: %w", path, err)
	}
	for model, price := range mine {
		table[model] = price
	}
	return table, nil
}

func parseTable(data []byte) (Table, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a misspelled rate would silently price at zero
	var table Table
	if err := dec.Decode(&table); err != nil {
		return nil, fmt.Errorf("parse prices: %w", err)
	}
	for model, p := range table {
		rates := []Rates{p.Rates}
		if p.LongPrompt != nil {
			rates = append(rates, p.LongPrompt.Rates)
		}
		for _, r := range rates {
			if r.Input <= 0 || r.Output <= 0 || r.CacheRead < 0 || r.CacheWrite5m < 0 || r.CacheWrite1h < 0 {
				return nil, fmt.Errorf("%s: input and output rates must be positive, others not negative", model)
			}
		}
	}
	return table, nil
}

var dateSuffix = regexp.MustCompile(`-\d{8}$`)

func (t Table) lookup(model string) (Price, bool) {
	if p, ok := t[model]; ok {
		return p, true
	}
	// "claude-x[1m]" and dated snapshots are priced as "claude-x".
	base, _, _ := strings.Cut(model, "[")
	p, ok := t[dateSuffix.ReplaceAllString(base, "")]
	return p, ok
}

// Estimate prices a request from the table. It reports false when the table has
// no rate for it, rather than guess: an unknown model, or fast mode.
//
// Only tokens are priced, so tool surcharges such as web search are left out.
func (t Table) Estimate(r APIRequest) (float64, bool) {
	p, ok := t.lookup(r.Model)
	if !ok || r.Speed == "fast" {
		return 0, false
	}
	rates := p.Rates
	if l := p.LongPrompt; l != nil && r.InputTokens+r.CacheReadTokens+r.CacheWriteTokens > l.OverTokens {
		rates = l.Rates
	}
	// Writes not broken down by lifetime get the shorter, cheaper one.
	fiveMinute := max(r.CacheWrite5mTokens, r.CacheWriteTokens-r.CacheWrite1hTokens)
	total := float64(r.InputTokens)*rates.Input +
		float64(r.OutputTokens)*rates.Output +
		float64(r.CacheReadTokens)*rates.CacheRead +
		float64(fiveMinute)*rates.CacheWrite5m +
		float64(r.CacheWrite1hTokens)*rates.CacheWrite1h
	return total / 1e6, true
}
