package ir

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

// fold performs exact int32 constant folding. Overflow and division by zero
// are deliberately left in IR, where they remain observable runtime errors.
func fold(op string, args []Operand) (Operand, bool) {
	for _, a := range args {
		if a.Kind == "ref" {
			return Operand{}, false
		}
	}
	var (
		value Operand
		trap  string
		ok    bool
	)
	switch len(args) {
	case 1:
		value, trap, ok = evalUnary(op, args[0])
	case 2:
		value, trap, ok = evalBinary(op, args[0], args[1])
	default:
		return Operand{}, false
	}
	if !ok || trap != "" {
		return Operand{}, false
	}
	return value, true
}

func removable(i Instruction) bool {
	switch i.Op {
	case "move", "length":
		return true
	case "unary":
		if i.Operator == "not" {
			return true
		}
		if i.Operator == "-" {
			_, ok := fold(i.Operator, i.Args)
			return ok
		}
		return false
	case "binary":
		switch i.Operator {
		case "==", "!=", "<", "<=", ">", ">=", "and", "or", "->":
			return true
		case "+", "-", "*", "/":
			_, ok := fold(i.Operator, i.Args)
			return ok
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
