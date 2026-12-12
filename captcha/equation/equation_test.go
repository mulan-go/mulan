package equation

import (
	"fmt"
	"image/png"
	"math/big"
	"os"
	"path/filepath"
	"testing"
)

func TestEquationGenerator(t *testing.T) {
	for _, digits := range []int{1, 2, 9, 10, 18, 19, 32} {
		generate := NewEquation(digits).Generator
		for range 64 {
			expr, answer := generate()
			if len(expr) != 2*digits+1 || expr[0] == '0' || expr[digits+1] == '0' {
				t.Fatalf("wrong operands for %d digits: %s", digits, expr)
			}
			x, okX := new(big.Int).SetString(expr[:digits], 10)
			y, okY := new(big.Int).SetString(expr[digits+1:], 10)
			if !okX || !okY {
				t.Fatalf("invalid operands: %q", expr)
			}
			want := new(big.Int)
			switch expr[digits] {
			case '+':
				want.Add(x, y)
			case '-':
				want.Sub(x, y)
			case '*':
				want.Mul(x, y)
			default:
				t.Fatalf("invalid expression: %q", expr)
			}
			if want.String() != answer || want.Sign() <= 0 || (expr[digits] != '*' && len(answer) != digits) {
				t.Fatalf("%s = %s, want %s", expr, answer, want)
			}
		}
	}
}

func TestEquation(t *testing.T) {
	ce := NewEquation(2)
	id, cd, img := ce.Draw()
	fmt.Printf("id: %s, result: %s, data: %+v\n", id, cd.Result, cd)
	// 输出文件
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "test.png"), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0600)
	if err != nil {
		t.Error(err)
	}
	defer f.Close()
	err = png.Encode(f, img)
	if err != nil {
		t.Error(err)
	}
}

func TestCreateB64(t *testing.T) {
	ce := NewEquation(2)
	id, result, _, err := ce.CreateB64()
	if err != nil {
		t.Error(err)
	}
	fmt.Println(id)
	fmt.Println(result)
	if ok, _ := ce.Check(id, result); !ok {
		t.Fail()
	}
}

func BenchmarkCreateEquation(b *testing.B) {
	ce := NewEquation(2)
	for b.Loop() {
		ce.Create()
	}
}
