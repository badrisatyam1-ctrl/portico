// Package pricing turns reported usage into priced meter dimensions using a
// plugin's manifest and, for models, the catalog.
package pricing

import (
	"sort"

	"github.com/caoergou/portico/internal/catalog"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/meter"
)

// Usage is what an adapter reports: dimension -> quantity. Models report
// input_tokens, output_tokens and cache_read_tokens; image adapters may report
// pixels to choose a tier.
type Usage map[string]float64

// Price computes meter dimensions for one call.
func Price(m *manifest.Manifest, cat *catalog.Catalog, model string, u Usage) []meter.Dim {
	if m.Kind == manifest.KindModel {
		return priceModel(m, cat, model, u)
	}
	var out []meter.Dim
	used := map[string]bool{}
	for _, md := range m.Meter {
		q, ok := u[md.Dim]
		if !ok {
			if n, isNum := md.Quantity.(int); isNum {
				q, ok = float64(n), true // e.g. quantity: 1 for a flat per-call dimension
			}
		}
		if !ok {
			continue
		}
		used[md.Dim] = true
		unit := md.Price.PerUnit
		if len(md.Price.Tiers) > 0 {
			unit = tierPrice(md.Price.Tiers, u["pixels"])
		}
		out = append(out, meter.Dim{Dim: md.Dim, Quantity: q, UnitPrice: unit, Currency: md.Price.Currency, Cost: q * unit})
	}
	// Report anything the manifest does not price, at zero cost, so nothing is lost.
	var rest []string
	for k := range u {
		if !used[k] && k != "pixels" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		out = append(out, meter.Dim{Dim: k, Quantity: u[k]})
	}
	return out
}

func tierPrice(tiers []manifest.Tier, pixels float64) float64 {
	for _, t := range tiers {
		if pixels <= t.MaxPixels {
			return t.PerUnit
		}
	}
	return tiers[len(tiers)-1].PerUnit
}

func priceModel(m *manifest.Manifest, cat *catalog.Catalog, model string, u Usage) []meter.Dim {
	in, out, cache, cur := 0.0, 0.0, 0.0, "USD"
	fromCatalog := false
	for _, md := range m.Meter {
		if md.Price.From == "catalog" {
			fromCatalog = true
		}
		if md.Price.InputPerMTok != 0 || md.Price.OutputPerMTok != 0 {
			in, out = md.Price.InputPerMTok, md.Price.OutputPerMTok
			if md.Price.Currency != "" {
				cur = md.Price.Currency
			}
		}
	}
	if fromCatalog && cat != nil {
		if cm, ok := cat.Lookup(m.Provider(), model); ok {
			in, out, cache, cur = cm.Input, cm.Output, cm.Cache, "USD"
		}
	}
	mk := func(dim string, q, perM float64) meter.Dim {
		return meter.Dim{Dim: dim, Quantity: q, UnitPrice: perM / 1e6, Currency: cur, Cost: q * perM / 1e6}
	}
	dims := []meter.Dim{mk("input_tokens", u["input_tokens"], in), mk("output_tokens", u["output_tokens"], out)}
	if u["cache_read_tokens"] > 0 {
		dims = append(dims, mk("cache_read_tokens", u["cache_read_tokens"], cache))
	}
	return dims
}

// Quantities flattens dims for quota accounting, adding "calls": 1 and "tokens".
func Quantities(dims []meter.Dim) map[string]float64 {
	q := map[string]float64{"calls": 1}
	for _, d := range dims {
		q[d.Dim] += d.Quantity
		if d.Dim == "input_tokens" || d.Dim == "output_tokens" {
			q["tokens"] += d.Quantity
		}
	}
	return q
}
