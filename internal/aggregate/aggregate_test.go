// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package aggregate

import (
	"math/rand/v2"
	"slices"
	"testing"
	"testing/quick"
	"time"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/model"
)

func loc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func row(ts time.Time, tool string, tokens int64) catalog.Row {
	return catalog.Row{Time: ts, Tool: tool, Model: "m", Events: 1, Tokens: model.TokenTotals{Input: tokens}, CostPico: tokens}
}

func TestBucketsDST(t *testing.T) {
	ny := loc(t, "America/New_York")
	// 2026-03-08: DST starts in New York (23-hour day); 2026-11-01 ends (25 hours).
	for _, day := range []time.Time{time.Date(2026, 3, 8, 0, 0, 0, 0, ny), time.Date(2026, 11, 1, 0, 0, 0, 0, ny)} {
		var rows []catalog.Row
		hours := 0
		for h := day.UTC(); h.Before(day.AddDate(0, 0, 1).UTC()); h = h.Add(time.Hour) {
			rows = append(rows, row(h, "a", 1))
			hours++
		}
		pts := Series(rows, Day, ny, time.Monday, "")
		if len(pts) != 1 || pts[0].Events != int64(hours) {
			t.Fatalf("%s: %d points, %+v", day.Format(time.DateOnly), len(pts), pts)
		}
		if hours != 23 && hours != 25 {
			t.Fatalf("DST day has %d hours", hours)
		}
	}
	be := loc(t, "Europe/Berlin")
	if got := BucketStart(time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC), Day, be, time.Monday); got.Day() != 29 {
		t.Fatal(got)
	}
}

func TestDayBoundary(t *testing.T) {
	sp := loc(t, "America/Sao_Paulo")
	a := time.Date(2026, 11, 2, 23, 59, 59, 0, sp)
	b := time.Date(2026, 11, 3, 0, 0, 0, 0, sp)
	if BucketStart(a, Day, sp, time.Monday).Equal(BucketStart(b, Day, sp, time.Monday)) {
		t.Fatal("23:59:59 and 00:00:00 in the same day")
	}
	// Month end and leap day.
	if got := BucketStart(time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC), Month, time.UTC, time.Monday); got.Month() != 2 || got.Day() != 1 {
		t.Fatal(got)
	}
}

func TestWeekStart(t *testing.T) {
	wed := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if got := BucketStart(wed, Week, time.UTC, time.Monday); got.Weekday() != time.Monday || got.Day() != 30 {
		t.Fatal(got)
	}
	if got := BucketStart(wed, Week, time.UTC, time.Sunday); got.Weekday() != time.Sunday || got.Day() != 29 {
		t.Fatal(got)
	}
	sun := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if got := BucketStart(sun, Week, time.UTC, time.Monday); got.Day() != 23 {
		t.Fatal(got)
	}
}

func TestHalfHourZones(t *testing.T) {
	for _, name := range []string{"Asia/Kolkata", "Asia/Kathmandu"} {
		l := loc(t, name)
		if !NeedsEventLevel(l, time.Time{}, time.Time{}) {
			t.Errorf("%s must use event-level queries", name)
		}
		// An event at 18:40 UTC is 00:10 next day in Kolkata.
		ts := time.Date(2026, 11, 2, 18, 40, 0, 0, time.UTC)
		got := BucketStart(ts, Day, l, time.Monday)
		if name == "Asia/Kolkata" && got.Day() != 3 {
			t.Errorf("Kolkata day %v", got)
		}
	}
	if NeedsEventLevel(loc(t, "America/Sao_Paulo"), time.Time{}, time.Time{}) || NeedsEventLevel(time.UTC, time.Time{}, time.Time{}) {
		t.Error("whole-hour zones flagged")
	}
}

func randomRows(r *rand.Rand, n int) []catalog.Row {
	out := make([]catalog.Row, n)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range out {
		out[i] = row(base.Add(time.Duration(r.IntN(24*400))*time.Hour), []string{"a", "b", "c"}[r.IntN(3)], int64(r.IntN(1000)))
	}
	return out
}

// Properties: order independence, timezone invariance of grand totals, days sum to months.
func TestAggregationProperties(t *testing.T) {
	zones := []*time.Location{time.UTC, loc(t, "America/New_York"), loc(t, "Asia/Tokyo"), loc(t, "Asia/Kolkata")}
	f := func(seed uint64, n uint8) bool {
		r := rand.New(rand.NewPCG(seed, 1))
		rows := randomRows(r, int(n)+1)
		total := Summarize(rows).Metrics
		shuffled := slices.Clone(rows)
		r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if Summarize(shuffled).Metrics != total {
			return false
		}
		for _, z := range zones {
			var days, months Metrics
			for _, p := range Series(shuffled, Day, z, time.Monday, "tool") {
				days.add(catalog.Row{Events: p.Events, Tokens: p.Tokens, CostPico: p.CostPico})
			}
			for _, p := range Series(rows, Month, z, time.Monday, "") {
				months.add(catalog.Row{Events: p.Events, Tokens: p.Tokens, CostPico: p.CostPico})
			}
			if days != total || months != total {
				return false
			}
		}
		return true
	}
	if err := quick.Check(f, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatal(err)
	}
}

func TestSummaryAndBreakdown(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	rows := []catalog.Row{row(base, "a", 10), row(base, "b", 30), row(base.Add(2*time.Hour), "a", 5)}
	rows[0].SessionID, rows[1].SessionID, rows[2].SessionID = "s1", "s2", "s1"
	rows[0].Tokens.CacheRead = 30
	s := Summarize(rows)
	if s.ActiveHours != 2 || s.Sessions != 2 || s.Total != 75 {
		t.Fatalf("%+v", s)
	}
	if got := CacheHitRatio(model.TokenTotals{Input: 10, CacheRead: 30}); got != 0.75 {
		t.Fatal(got)
	}
	bd := Breakdown(rows, "tool")
	if bd[0].Key != "a" || bd[0].Total != 45 || bd[0].Sessions != 1 || bd[1].Key != "b" {
		t.Fatalf("%+v", bd)
	}
	if _, err := ParseGranularity("year"); err == nil {
		t.Error("year accepted")
	}
}
