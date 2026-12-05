package ir

import "math/big"

type Options struct {
	Constants bool `json:"constants"`
	Algebra   bool `json:"algebra"`
	DCE       bool `json:"dce"`
}

func DefaultOptions() Options { return Options{Constants: true, Algebra: true, DCE: true} }

// Optimize returns an independent copy. Facts are discarded at every block
// boundary; a loop's entry values must never be assumed on its back edge.
func Optimize(p *Program, options Options) *Program {
	out := Clone(p)
	for _, f := range out.Functions {
		for _, b := range f.Blocks {
			constants := map[string]Operand{}
			for index := range b.Instructions {
				i := &b.Instructions[index]
				if options.Constants {
					for j, a := range i.Args {
						if a.Kind == "ref" {
							if value, ok := constants[a.Value]; ok {
								i.Args[j] = value
							}
						}
					}
				}
				if options.Constants && (i.Op == "unary" || i.Op == "binary") {
					if value, ok := fold(i.Operator, i.Args); ok {
						i.Op, i.Operator, i.Args = "move", "", []Operand{value}
					}
				}
				if options.Algebra && i.Op == "binary" {
					if value, ok := simplify(i.Operator, i.Args); ok {
						i.Op, i.Operator, i.Args = "move", "", []Operand{value}
					}
				}
				for _, d := range i.Dests {
					delete(constants, d)
				}
				if i.Op == "move" && i.Args[0].Kind != "ref" {
					constants[i.Dests[0]] = i.Args[0]
				}
			}
			if options.Constants {
				for j, a := range b.Terminator.Args {
					if a.Kind == "ref" {
						if value, ok := constants[a.Value]; ok {
							b.Terminator.Args[j] = value
						}
					}
				}
			}
		}
		if options.DCE {
			eliminate(f)
		}
	}
	return out
}

func simplify(op string, args []Operand) (Operand, bool) {
	a, b := args[0], args[1]
	is := func(x Operand, value string) bool { return x.Kind == "int" && x.Value == value }
	switch op {
	case "+":
		if is(a, "0") {
			return b, true
		}
		if is(b, "0") {
			return a, true
		}
	case "-":
		if is(b, "0") {
			return a, true
		}
		if a == b {
			return Int("0"), true
		}
	case "*":
		if is(a, "0") || is(b, "0") {
			return Int("0"), true
		}
		if is(a, "1") {
			return b, true
		}
		if is(b, "1") {
			return a, true
		}
	case "/":
		if is(b, "1") {
			return a, true
		}
	}
	return Operand{}, false
}

// fold uses arbitrary precision and truncating division. Division by zero is
// deliberately left in IR, where it remains an observable runtime error.
func fold(op string, args []Operand) (Operand, bool) {
	for _, a := range args {
		if a.Kind == "ref" {
			return Operand{}, false
		}
	}
	a := args[0]
	if len(args) == 1 {
		if op == "not" && a.Kind == "bool" {
			return Bool(a.Value != "true"), true
		}
		if op == "-" && a.Kind == "int" {
			x, ok := new(big.Int).SetString(a.Value, 10)
			if ok {
				return Int(x.Neg(x).String()), true
			}
		}
		return Operand{}, false
	}
	b := args[1]
	if a.Kind == "bool" && b.Kind == "bool" {
		x, y := a.Value == "true", b.Value == "true"
		switch op {
		case "and":
			return Bool(x && y), true
		case "or":
			return Bool(x || y), true
		case "->":
			return Bool(!x || y), true
		case "==":
			return Bool(x == y), true
		case "!=":
			return Bool(x != y), true
		}
	}
	if a.Kind != "int" || b.Kind != "int" {
		return Operand{}, false
	}
	x, ok := new(big.Int).SetString(a.Value, 10)
	if !ok {
		return Operand{}, false
	}
	y, ok := new(big.Int).SetString(b.Value, 10)
	if !ok {
		return Operand{}, false
	}
	z := new(big.Int)
	switch op {
	case "+":
		z.Add(x, y)
	case "-":
		z.Sub(x, y)
	case "*":
		z.Mul(x, y)
	case "/":
		if y.Sign() == 0 {
			return Operand{}, false
		}
		z.Quo(x, y)
	case "==":
		return Bool(x.Cmp(y) == 0), true
	case "!=":
		return Bool(x.Cmp(y) != 0), true
	case "<":
		return Bool(x.Cmp(y) < 0), true
	case "<=":
		return Bool(x.Cmp(y) <= 0), true
	case ">":
		return Bool(x.Cmp(y) > 0), true
	case ">=":
		return Bool(x.Cmp(y) >= 0), true
	default:
		return Operand{}, false
	}
	return Int(z.String()), true
}

func removable(i Instruction) bool {
	switch i.Op {
	case "move", "unary":
		return true
	case "binary":
		if i.Operator != "/" {
			return true
		}
		if i.Args[1].Kind == "int" {
			x, ok := new(big.Int).SetString(i.Args[1].Value, 10)
			return ok && x.Sign() != 0
		}
	}
	// Calls, checks and potentially trapping array operations are observable.
	return false
}

func eliminate(f *Function) {
	for changed := true; changed; {
		changed = false
		liveness := Live(f)
		for _, b := range f.Blocks {
			live := names(liveness.Out[b.Label])
			live.addArgs(b.Terminator.Args)
			kept := make([]Instruction, 0, len(b.Instructions))
			for j := len(b.Instructions) - 1; j >= 0; j-- {
				i := b.Instructions[j]
				needed := false
				for _, d := range i.Dests {
					needed = needed || live[d]
				}
				if len(i.Dests) > 0 && !needed && removable(i) {
					changed = true
					continue
				}
				for _, d := range i.Dests {
					delete(live, d)
				}
				live.addArgs(i.Args)
				kept = append(kept, i)
			}
			for l, r := 0, len(kept)-1; l < r; l, r = l+1, r-1 {
				kept[l], kept[r] = kept[r], kept[l]
			}
			b.Instructions = kept
		}
	}
}
