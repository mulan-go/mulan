package core

import (
	crand "crypto/rand"
	"encoding/hex"
	"image/color"
	"math"
	"math/big"
	"strconv"

	"golang.org/x/image/math/fixed"
)

const letterBytes = "1234567890abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func RandomCode() string {
	n, err := crand.Int(crand.Reader, big.NewInt(900000))
	if err != nil {
		return ""
	}
	return strconv.Itoa(int(n.Int64()) + 100000)
}

func RandomBytes(n int) []byte {
	return RandomSpecialBytes(n, letterBytes)
}

func RandomSpecialBytes(n int, special string) []byte {
	if n <= 0 || len(special) == 0 {
		return nil
	}
	b := make([]byte, n)
	limit := big.NewInt(int64(len(special)))
	for i := range b {
		index, err := crand.Int(crand.Reader, limit)
		if err != nil {
			return nil
		}
		b[i] = special[index.Int64()]
	}
	return b
}

func RandomBytesHex(n int) string {
	return hex.EncodeToString(RandomBytes(n))
}

func RandomString(n int) string {
	return string(RandomBytes(n))
}

func abs(x int) int {
	return int(math.Abs(float64(x)))
}

func drawRect(fr fixed.Rectangle26_6) (x, y, width, height int) {
	return 0, 0, int(fr.Max.X+fr.Min.X) >> 6, int(fr.Max.Y+fr.Min.Y)>>6 + 1
}

func randColor() color.Color {
	buf := make([]byte, 4)
	crand.Read(buf)
	return color.RGBA{buf[0], buf[1], buf[2], 0xff}
}

func randColorAlpha() color.Color {
	buf := make([]byte, 4)
	crand.Read(buf)
	return color.RGBA{buf[0], buf[1], buf[2], buf[3]}
}
