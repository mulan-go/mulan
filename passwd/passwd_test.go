package passwd

import "testing"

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
