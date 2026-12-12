package passwd

import (
	"bytes"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, tt := range []struct {
		value    string
		strength Strength
		mask     Combination
	}{
		{"", Weak, 0},
		{"123", Low, Number},
		{"AA!", Medium, Uppercase | Special},
		{"aA1", High, Word},
		{"aA1!", High, All},
	} {
		if strength, mask := Check(tt.value); strength != tt.strength || mask != tt.mask {
			t.Errorf("Check(%q) = %d, %d; want %d, %d", tt.value, strength, mask, tt.strength, tt.mask)
		}
	}
}

func TestGenerate(t *testing.T) {
	for _, mask := range []Combination{Lowercase, Uppercase, Number, Special, Word, All} {
		for _, n := range []int{1, 3, 16} {
			value := Generate(n, mask)
			_, got := Check(value)
			if len(value) != n || got == 0 || got&^mask != 0 {
				t.Errorf("length %d, mask %d: got length %d, mask %d", n, mask, len(value), got)
			}
		}
	}
	if Generate(12, 0) != "" || Generate(-1, All) != "" {
		t.Fatal("expected empty output for invalid arguments")
	}
}

func TestGenerateCombinations(t *testing.T) {
	for mask := Combination(1); mask <= All; mask++ {
		want := ""
		for flag, chars := range map[Combination]string{
			Lowercase: "abcdefghijklmnopqrstuvwxyz",
			Uppercase: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
			Number:    "0123456789",
			Special:   specialWord,
		} {
			if mask&flag != 0 {
				want += chars
			}
		}
		for _, length := range []int{1, 64, 129} {
			got := Generate(length, mask|1<<10)
			if len(got) != length || strings.Trim(got, want) != "" {
				t.Fatalf("invalid output for mask %d, length %d", mask, length)
			}
		}
	}
}

func TestGenerateRejectsIncompleteRange(t *testing.T) {
	// For a decimal alphabet, only 0..249 map to complete groups of ten.
	var stream [256]byte
	for i := range stream {
		stream[i] = byte(255 - i)
	}
	if got := generate(bytes.NewReader(stream[:]), 250, Number); got != strings.Repeat("9876543210", 25) {
		t.Fatal("uneven decimal sampling")
	}
	if got := generate(bytes.NewReader(stream[:]), 251, Number); got != "" {
		t.Fatal("expected empty output when randomness is exhausted")
	}
}

func BenchmarkGenerate(b *testing.B) {
	for _, tc := range []struct {
		name   string
		mask   Combination
		length int
	}{
		{"Digits6", Number, 6},
		{"All16", All, 16},
		{"Word64", Word, 64},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				Generate(tc.length, tc.mask)
			}
		})
	}
}
