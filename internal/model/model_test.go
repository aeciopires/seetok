// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package model

import (
	json "encoding/json/v2"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJSONRoundTrip(t *testing.T) {
	ts := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	values := []any{
		&UsageEvent{Key: "k", Tool: "t", Provider: "p", Model: "m", ProjectID: "pr", SessionID: "s", Timestamp: ts,
			Tokens: TokenCounts{1, 2, 3, 4, 5, 6, true, true}, ServerTools: ServerToolUse{1, 2}, CostPicoUSD: new(int64(7)),
			ReportedCostPicoUSD: new(int64(8)), PriceStatus: PricePartial, PriceTableVersion: "v", Sidechain: true, ContextPeak: 9},
		&Session{ID: "s", Tool: "t", StartedAt: ts, EndedAt: ts, Events: 2, Models: []string{"a"}, Tokens: TokenTotals{1, 2, 3, 4, 5, 6}, CostPico: 3},
		&Source{ID: "i", Tool: "t", Kind: "k", Origin: OriginFlag, Status: SourceOK, LastSeenAt: ts},
		&Snapshot{ID: 1, Trigger: "cli", Status: SnapshotCompleted, StartedAt: ts, PerSource: map[string]SourceStats{"a": {FilesSeen: 1}}},
		&CurrencyRate{Code: "BRL", PerUSD: "5.5", AsOf: ts, Source: "user"},
	}
	for _, v := range values {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		back := reflect.New(reflect.TypeOf(v).Elem()).Interface()
		// json/v2 rejects duplicate member names, so a duplicate tag would fail here.
		if err := json.Unmarshal(data, back); err != nil {
			t.Fatalf("%T: %v", v, err)
		}
		again, _ := json.Marshal(back)
		if string(again) != string(data) {
			t.Errorf("%T round trip:\n%s\n%s", v, data, again)
		}
	}
}

// TestNoInternalFieldsExported walks exported types: paths and origins must be json:"-".
func TestNoInternalFieldsExported(t *testing.T) {
	must := map[reflect.Type][]string{
		reflect.TypeFor[UsageEvent](): {"Origin", "ProjectPath"},
		reflect.TypeFor[Project]():    {"Path"},
		reflect.TypeFor[Source]():     {"Path"},
	}
	for typ, fields := range must {
		for _, f := range fields {
			sf, ok := typ.FieldByName(f)
			if !ok || sf.Tag.Get("json") != "-" {
				t.Errorf("%s.%s must be tagged json:\"-\"", typ.Name(), f)
			}
		}
	}
	data, _ := json.Marshal(Source{Path: "/home/x/secret"})
	if strings.Contains(string(data), "secret") {
		t.Fatal("path leaked")
	}
}

func TestMoreCompleteThan(t *testing.T) {
	a := TokenCounts{Input: 10, Output: 5}
	cases := []struct {
		b    TokenCounts
		want bool
	}{
		{TokenCounts{Input: 10, Output: 50}, true},
		{TokenCounts{Input: 10, Output: 5}, false},
		{TokenCounts{Input: 9, Output: 50}, false},
		{TokenCounts{Input: 10, Output: 5, CacheRead: 1}, true},
	}
	for _, c := range cases {
		if got := c.b.MoreCompleteThan(a); got != c.want {
			t.Errorf("%+v > %+v = %v, want %v", c.b, a, got, c.want)
		}
	}
}

func TestBilledOutput(t *testing.T) {
	if (TokenCounts{Output: 10, Reasoning: 4, ReasoningInOutput: true}).BilledOutput() != 10 {
		t.Error("reasoning counted twice")
	}
	if (TokenCounts{Output: 10, Reasoning: 4}).BilledOutput() != 14 {
		t.Error("separate reasoning not billed")
	}
}

func TestParseUSDPerMTok(t *testing.T) {
	cases := map[string]int64{"3": 3_000_000, "0.125": 125_000, "$1.50": 1_500_000, "0.000001": 1, "1,000": 1_000_000_000}
	for in, want := range cases {
		got, err := ParseUSDPerMTok(in)
		if err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "-1", "0.0000001"} {
		if _, err := ParseUSDPerMTok(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMoneyOverflow(t *testing.T) {
	if _, err := AddPico(math.MaxInt64, 1); err == nil {
		t.Error("overflow not detected")
	}
	if _, err := MulPico(math.MaxInt64/2, 3); err == nil {
		t.Error("mul overflow not detected")
	}
	if v, err := AddPico(1, 2); err != nil || v != 3 {
		t.Error("add")
	}
}

func TestRoundHalfEven(t *testing.T) {
	cases := []struct {
		s    string
		want int64
	}{{"2.5", 2}, {"3.5", 4}, {"-2.5", -2}, {"2.4999", 2}, {"2.51", 3}}
	for _, c := range cases {
		var r = mustRat(t, c.s)
		got, err := RoundRat(r)
		if err != nil || got != c.want {
			t.Errorf("round(%s) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestNormalizeModelID(t *testing.T) {
	cases := map[string]string{
		"claude-sonnet-4-5-20250929": "claude-sonnet-4-5",
		"Claude-Opus-4-5@20251101":   "claude-opus-4-5",
		"claude-opus-5-5[1m]":        "claude-opus-5-5",
		"gpt-5.4":                    "gpt-5.4",
	}
	for in, want := range cases {
		if got := NormalizeModelID(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}
