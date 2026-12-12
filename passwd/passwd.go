package passwd

import (
	"crypto/rand"
	"io"
	"math/bits"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const specialWord = "()`!@#$%^&*_-+=|{}[]:;'<>,.?"

// Encrypt - Encrypt password to bcrypt hash
func Encrypt(password string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return string(hash)
}

// Verify - Verify bcrypt hash password
func Verify(hash, password string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

type (
	Strength    int
	Combination int
)

const (
	Weak Strength = iota
	Low
	Medium
	High
)

const (
	Lowercase Combination = 1 << iota
	Uppercase
	Number
	Special

	Alpha = Lowercase | Uppercase
	Word  = Alpha | Number
	All   = Word | Special
)

// Check reports the character classes present and a strength capped at High.
func Check(password string) (Strength, Combination) {
	var mask Combination
	for _, p := range password {
		switch {
		case p >= '0' && p <= '9':
			mask |= Number
		case p >= 'A' && p <= 'Z':
			mask |= Uppercase
		case p >= 'a' && p <= 'z':
			mask |= Lowercase
		case p >= '!' && p <= '~':
			mask |= Special
		}
	}
	return min(High, Strength(bits.OnesCount(uint(mask)))), mask
}

// Generate samples from the allowed classes. Invalid lengths and empty sets return "".
func Generate(length int, c Combination) string {
	return generate(rand.Reader, length, c)
}

func generate(random io.Reader, length int, c Combination) string {
	if length <= 0 || c&All == 0 {
		return ""
	}
	const lower = "abcdefghijklmnopqrstuvwxyz"
	const upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const digits = "0123456789"
	alphabet := make([]byte, 0, len(lower)+len(upper)+len(digits)+len(specialWord))
	if c&Lowercase != 0 {
		alphabet = append(alphabet, lower...)
	}
	if c&Uppercase != 0 {
		alphabet = append(alphabet, upper...)
	}
	if c&Number != 0 {
		alphabet = append(alphabet, digits...)
	}
	if c&Special != 0 {
		alphabet = append(alphabet, specialWord...)
	}

	// Reject the incomplete final range so each character has equal probability.
	limit := 256 - 256%len(alphabet)
	var buf [64]byte
	var password strings.Builder
	password.Grow(length)
	for {
		if _, err := io.ReadFull(random, buf[:]); err != nil {
			return ""
		}
		for _, v := range buf {
			if int(v) >= limit {
				continue
			}
			password.WriteByte(alphabet[int(v)%len(alphabet)])
			if password.Len() == length {
				return password.String()
			}
		}
	}
}
