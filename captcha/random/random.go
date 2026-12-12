package random

import (
	"github.com/mulan-go/mulan/captcha/core"
)

type LetterType int

const (
	LetterDigits LetterType = 1
	// Preserve the existing values for callers storing a letter mask.
	LetterLower LetterType = 4
	LetterUpper LetterType = 8

	lowerLetters = "abcdefghijklmnopqrstuvwxyz"
	upperLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digitLetters = "0123456789"
)

var _ core.ICaptcha = (*Random)(nil)

type Random struct {
	*core.Captcha
}

func randomGenerator(count int, lType LetterType) core.Generator {
	letters := ""
	if lType&LetterDigits != 0 {
		letters += digitLetters
	}
	if lType&LetterLower != 0 {
		letters += lowerLetters
	}
	if lType&LetterUpper != 0 {
		letters += upperLetters
	}
	if letters == "" {
		letters = digitLetters
	}
	return func() (content, result string) {
		content = string(core.RandomSpecialBytes(count, letters))
		return content, content
	}
}

func NewRandom(count int, letterType LetterType, opts ...core.Option) *Random {
	if count <= 0 {
		count = 6
	}
	c := core.DefaultCaptcha().
		Options(
			append(
				opts,
				core.WithGenerator(
					randomGenerator(count, letterType),
				),
			)...,
		).Init()
	return &Random{Captcha: c}
}
