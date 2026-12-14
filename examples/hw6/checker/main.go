// Command checker is an empirical harness for the HW6 Hoare-logic examples.
// It compiles every example through the project pipeline, checks each concrete
// input against the declared precondition, runs the reference interpreter and
// checks the output against the expected postcondition.
//
// It does not replace a proof: it only demonstrates that P and Q are consistent
// with the implementation on a finite set of inputs.
package main

import (
	"fmt"
	"os"
	"strconv"

	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/semantic"
)

const maxSteps = 1_000_000

type testCase struct {
	name string
	args []int64
	pre  func(a []int64) bool
	post func(a []int64, out []int64) bool
}

type example struct {
	file    string
	fn      string
	results []string
	cases   []testCase
}

func main() {
	examples := []example{
		{
			file: "examples/hw6/sign.funny", fn: "sign",
			results: []string{"s"},
			cases: []testCase{
				{"x=-7", []int64{-7}, always, signPost},
				{"x=-1", []int64{-1}, always, signPost},
				{"x=0", []int64{0}, always, signPost},
				{"x=1", []int64{1}, always, signPost},
				{"x=42", []int64{42}, always, signPost},
			},
		},
		{
			file: "examples/hw6/divmod.funny", fn: "divmod",
			results: []string{"q", "r"},
			cases: []testCase{
				{"a=0 b=1", []int64{0, 1}, divmodPre, divmodPost},
				{"a=0 b=5", []int64{0, 5}, divmodPre, divmodPost},
				{"a=1 b=1", []int64{1, 1}, divmodPre, divmodPost},
				{"a=7 b=3", []int64{7, 3}, divmodPre, divmodPost},
				{"a=9 b=9", []int64{9, 9}, divmodPre, divmodPost},
				{"a=20 b=6", []int64{20, 6}, divmodPre, divmodPost},
				{"a=100 b=7", []int64{100, 7}, divmodPre, divmodPost},
			},
		},
		{
			file: "examples/hw6/gcd.funny", fn: "gcd",
			results: []string{"z"},
			cases: []testCase{
				{"a=1 b=1", []int64{1, 1}, gcdPre, gcdPost},
				{"a=2 b=2", []int64{2, 2}, gcdPre, gcdPost},
				{"a=6 b=4", []int64{6, 4}, gcdPre, gcdPost},
				{"a=4 b=6", []int64{4, 6}, gcdPre, gcdPost},
				{"a=12 b=18", []int64{12, 18}, gcdPre, gcdPost},
				{"a=7 b=13", []int64{7, 13}, gcdPre, gcdPost},
				{"a=100 b=75", []int64{100, 75}, gcdPre, gcdPost},
				{"a=13 b=13", []int64{13, 13}, gcdPre, gcdPost},
			},
		},
		{
			file: "examples/hw6/sqrt.funny", fn: "sqrt",
			results: []string{"i"},
			cases: []testCase{
				{"n=0", []int64{0}, sqrtPre, sqrtPost},
				{"n=1", []int64{1}, sqrtPre, sqrtPost},
				{"n=2", []int64{2}, sqrtPre, sqrtPost},
				{"n=3", []int64{3}, sqrtPre, sqrtPost},
				{"n=4", []int64{4}, sqrtPre, sqrtPost},
				{"n=8", []int64{8}, sqrtPre, sqrtPost},
				{"n=15", []int64{15}, sqrtPre, sqrtPost},
				{"n=16", []int64{16}, sqrtPre, sqrtPost},
				{"n=17", []int64{17}, sqrtPre, sqrtPost},
				{"n=24", []int64{24}, sqrtPre, sqrtPost},
				{"n=25", []int64{25}, sqrtPre, sqrtPost},
				{"n=26", []int64{26}, sqrtPre, sqrtPost},
				{"n=1000000", []int64{1000000}, sqrtPre, sqrtPost},
			},
		},
	}

	total, passed := 0, 0
	for _, ex := range examples {
		program, err := compile(ex.file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", ex.file, err)
			os.Exit(1)
		}
		for _, tc := range ex.cases {
			total++
			if !tc.pre(tc.args) {
				fmt.Printf("%s %s: FAIL (precondition is false on input)\n", ex.fn, tc.name)
				continue
			}
			args := make([]ir.Value, len(tc.args))
			for i, v := range tc.args {
				args[i] = ir.Integer(v)
			}
			values, err := ir.Execute(program, ex.fn, args, maxSteps)
			if err != nil {
				fmt.Printf("%s %s: FAIL (%v)\n", ex.fn, tc.name, err)
				continue
			}
			out, err := integers(values)
			if err != nil {
				fmt.Printf("%s %s: FAIL (%v)\n", ex.fn, tc.name, err)
				continue
			}
			if !tc.post(tc.args, out) {
				fmt.Printf("%s %s: FAIL (postcondition, got %s)\n", ex.fn, tc.name, format(ex.results, out))
				continue
			}
			passed++
			fmt.Printf("%s %s: PASS (%s)\n", ex.fn, tc.name, format(ex.results, out))
		}
	}

	fmt.Printf("HW6 checker: %d/%d PASS\n", passed, total)
	if passed != total {
		os.Exit(1)
	}
}

func compile(filename string) (*ir.Program, error) {
	source, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	_, minimal, err := lexer.Build()
	if err != nil {
		return nil, fmt.Errorf("build lexer: %w", err)
	}
	tokens, err := lexer.Scan(minimal, string(source))
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if len(diagnostics) != 0 {
		return nil, fmt.Errorf("parse: %v", diagnostics[0])
	}
	if diagnostics = semantic.Check(program); len(diagnostics) != 0 {
		return nil, fmt.Errorf("check: %v", diagnostics[0])
	}
	result, diagnostics := ir.Generate(program)
	if len(diagnostics) != 0 {
		return nil, fmt.Errorf("lower: %v", diagnostics[0])
	}
	return result, nil
}

func integers(values []ir.Value) ([]int64, error) {
	out := make([]int64, len(values))
	for i, v := range values {
		if v.Kind != "int" {
			return nil, fmt.Errorf("result %d has kind %q, want int", i, v.Kind)
		}
		n, err := strconv.ParseInt(v.Integer, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("result %d: %w", i, err)
		}
		out[i] = n
	}
	return out, nil
}

func format(names []string, values []int64) string {
	out := ""
	for i, v := range values {
		if i != 0 {
			out += ", "
		}
		out += fmt.Sprintf("%s=%d", names[i], v)
	}
	return out
}

func always([]int64) bool { return true }

func signPost(a, out []int64) bool {
	x, s := a[0], out[0]
	return (x < 0 && s == -1) || (x == 0 && s == 0) || (x > 0 && s == 1)
}

func divmodPre(a []int64) bool { return a[0] >= 0 && a[1] > 0 }

func divmodPost(a, out []int64) bool {
	q, r := out[0], out[1]
	return q*a[1]+r == a[0] && r >= 0 && r < a[1]
}

func gcdPre(a []int64) bool { return a[0] > 0 && a[1] > 0 }

func gcdPost(a, out []int64) bool {
	z := out[0]
	return z > 0 && a[0]%z == 0 && a[1]%z == 0 && z == gcd(a[0], a[1])
}

func sqrtPre(a []int64) bool { return a[0] >= 0 }

func sqrtPost(a, out []int64) bool {
	i, n := out[0], a[0]
	return i*i <= n && (i+1)*(i+1) > n
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
