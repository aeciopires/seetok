// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package model

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
)

// PicoPerUSD is the number of pico-USD in one USD (plan 6.3).
const PicoPerUSD = 1_000_000_000_000

// ErrOverflow is returned when a money sum does not fit in int64.
var ErrOverflow = errors.New("money overflow")

// AddPico adds two pico-USD values and reports an overflow instead of wrapping.
func AddPico(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, ErrOverflow
	}
	return a + b, nil
}

// MulPico multiplies a count by a per-unit pico price with overflow detection.
func MulPico(count, price int64) (int64, error) {
	if count == 0 || price == 0 {
		return 0, nil
	}
	r := count * price
	if r/count != price || (count == -1 && price == math.MinInt64) {
		return 0, ErrOverflow
	}
	return r, nil
}

// ParseUSDPerMTok parses a decimal USD-per-million-tokens string ("3", "0.125",
// "$1.50") into pico-USD per token. It is exact for up to 6 decimal places and
// fails for values that cannot be represented exactly.
func ParseUSDPerMTok(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "$"))
	s = strings.ReplaceAll(s, ",", "")
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, fmt.Errorf("invalid price %q", s)
	}
	if r.Sign() < 0 {
		return 0, fmt.Errorf("negative price %q", s)
	}
	// USD/MTok -> pico-USD/token: x * 1e12 / 1e6 = x * 1e6
	r.Mul(r, big.NewRat(1_000_000, 1))
	if !r.IsInt() {
		return 0, fmt.Errorf("price %q has more than 6 decimal places", s)
	}
	if !r.Num().IsInt64() {
		return 0, fmt.Errorf("price %q too large", s)
	}
	return r.Num().Int64(), nil
}

// ParseUSD parses a decimal USD amount into pico-USD (exact, up to 12 decimals).
func ParseUSD(s string) (int64, error) {
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	r.Mul(r, big.NewRat(PicoPerUSD, 1))
	return RoundRat(r)
}

// USDFloat converts pico-USD to a float64 USD amount for display and JSON
// convenience fields only. Computations never use floats.
func USDFloat(pico int64) float64 {
	f, _ := new(big.Rat).SetFrac64(pico, PicoPerUSD).Float64()
	return f
}

// FormatPerMTok formats a pico-USD-per-token price as USD per MTok.
func FormatPerMTok(pico int64) string {
	return new(big.Rat).SetFrac64(pico, 1_000_000).FloatString(6)
}

// RoundRat rounds a rational half-even to int64.
func RoundRat(r *big.Rat) (int64, error) {
	num, den := new(big.Int).Set(r.Num()), new(big.Int).Set(r.Denom())
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	// compare 2|m| with den
	m2 := new(big.Int).Abs(m)
	m2.Lsh(m2, 1)
	switch c := m2.Cmp(den); {
	case c > 0, c == 0 && q.Bit(0) == 1:
		if r.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return 0, ErrOverflow
	}
	return q.Int64(), nil
}
