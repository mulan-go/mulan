package equation

import (
	crand "crypto/rand"
	"math"
	"math/big"
	"math/rand"
	"strconv"

	"github.com/mulan-go/mulan/captcha/core"
)

const (
	equationMethodAdd = iota // x + y = z
	equationMethodSub        // x - y = z
	equationMethodMul        // x * y = z
	equationMethods
)

var _ core.ICaptcha = (*Equation)(nil)

type Equation struct {
	*core.Captcha
}

func NewEquation(bit int, opts ...core.Option) *Equation {
	if bit <= 0 {
		panic("bit must be greater than 0")
	}
	c := core.DefaultCaptcha().Options(opts...).
		Options(core.WithGenerator(equationGenerator(bit))).Init()
	return &Equation{Captcha: c}
}

func equationGenerator(bit int) core.Generator {
	// Two nine-digit operands always multiply without overflowing int64.
	if bit > 9 {
		return bigEquationGenerator(bit)
	}
	minNum := int64(math.Pow10(bit - 1))
	number := core.BitNumInt63n(bit)
	return func() (content, result string) {
		op := rand.Intn(equationMethods)
		if op == equationMethodMul {
			x, y := number(), number()
			return strconv.FormatInt(x, 10) + "*" + strconv.FormatInt(y, 10), strconv.FormatInt(x*y, 10)
		}
		// Choose a sum and a split so both operands and the sum have bit digits.
		sum := 2*minNum + rand.Int63n(8*minNum)
		x := minNum + rand.Int63n(sum-2*minNum+1)
		return additionOrSubtraction(op, strconv.FormatInt(x, 10), strconv.FormatInt(sum-x, 10), strconv.FormatInt(sum, 10))
	}
}

func additionOrSubtraction(op int, x, y, sum string) (string, string) {
	if op == equationMethodAdd {
		return x + "+" + y, sum
	}
	return sum + "-" + y, x
}

func bigEquationGenerator(bit int) core.Generator {
	minNum := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(bit-1)), nil)
	maxOffset := new(big.Int).Mul(minNum, big.NewInt(9))
	sumOffset := new(big.Int).Mul(minNum, big.NewInt(8))
	pick := func(n *big.Int) *big.Int {
		v, err := crand.Int(crand.Reader, n)
		if err != nil {
			panic(err)
		}
		return v
	}
	return func() (string, string) {
		op := rand.Intn(equationMethods)
		if op == equationMethodMul {
			x := new(big.Int).Add(minNum, pick(maxOffset))
			y := new(big.Int).Add(minNum, pick(maxOffset))
			return x.String() + "*" + y.String(), new(big.Int).Mul(x, y).String()
		}
		extra := pick(sumOffset)
		split := pick(new(big.Int).Add(extra, big.NewInt(1)))
		x := new(big.Int).Add(minNum, split)
		y := new(big.Int).Add(minNum, extra.Sub(extra, split))
		sum := new(big.Int).Add(x, y)
		return additionOrSubtraction(op, x.String(), y.String(), sum.String())
	}
}
