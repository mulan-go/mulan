package passwd

import (
	"crypto/rand"
	"math/big"
	"math/bits"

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
	var alphabet string
	if c&Lowercase != 0 {
		alphabet += "abcdefghijklmnopqrstuvwxyz"
	}
	if c&Uppercase != 0 {
		alphabet += "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	}
	if c&Number != 0 {
		alphabet += "0123456789"
	}
	if c&Special != 0 {
		alphabet += specialWord
	}
	if length <= 0 || alphabet == "" {
		return ""
	}

	password := make([]byte, length)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range password {
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return ""
		}
		password[i] = alphabet[index.Int64()]
	}
	return string(password)
}
