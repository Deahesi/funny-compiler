// Package tv implements translation validation for straight-line TAC blocks:
// it encodes a before/after block pair as SMT-LIB and checks equivalence with Z3.
package tv

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"compiler/internal/ast"
	"compiler/internal/ir"
)

// Available reports whether z3 can be found in PATH.
func Available() bool {
	_, err := exec.LookPath("z3")
	return err == nil
}

// Check runs z3 on the given SMT-LIB files and returns the solver status
// ("sat" or "unsat") and, for sat, the printed model (if any).
func Check(files []string) (status, model string, err error) {
	if len(files) == 0 {
		return "", "", fmt.Errorf("tv: no input files")
	}
	path, err := exec.LookPath("z3")
	if err != nil {
		return "", "", fmt.Errorf("tv: z3 not found in PATH: %w", err)
	}
	cmd := exec.Command(path, files...)
	out, runErr := cmd.CombinedOutput()
	text := string(out)
	lines := strings.Split(text, "\n")
	statusIndex := -1
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case "unsat":
			status, statusIndex = "unsat", i
		case "sat":
			status, statusIndex = "sat", i
		}
		if statusIndex >= 0 {
			break
		}
	}
	if statusIndex < 0 {
		if runErr != nil {
			return "", "", fmt.Errorf("tv: z3 %v: %w: %s", files, runErr, strings.TrimSpace(text))
		}
		return "", "", fmt.Errorf("tv: z3 %v: no sat/unsat in output: %s", files, strings.TrimSpace(text))
	}
	if status == "unsat" {
		// A trailing (get-model) after unsat may make z3 print an error or
		// exit non-zero; the unsat verdict is still valid.
		return "unsat", "", nil
	}
	model = strings.TrimSpace(strings.Join(lines[statusIndex+1:], "\n"))
	return status, model, nil
}

// Corrupt intentionally breaks one x+0 -> x simplification in after by
// rewriting it to x+1. It returns true if a matching rule was corrupted.
func Corrupt(before, after *ir.Program) bool {
	if before == nil || after == nil {
		return false
	}
	beforeFunctions := map[string]*ir.Function{}
	for _, f := range before.Functions {
		beforeFunctions[f.Name] = f
	}
	for _, af := range after.Functions {
		bf, ok := beforeFunctions[af.Name]
		if !ok {
			continue
		}
		beforeBlocks := map[string]*ir.Block{}
		for _, b := range bf.Blocks {
			beforeBlocks[b.Label] = b
		}
		for _, ab := range af.Blocks {
			bb, ok := beforeBlocks[ab.Label]
			if !ok {
				continue
			}
			for i := range ab.Instructions {
				ins := &ab.Instructions[i]
				if ins.Op != "move" || len(ins.Dests) != 1 || len(ins.Args) != 1 || ins.Args[0].Kind != "ref" {
					continue
				}
				if !hasAddZeroRule(bb, ins.Dests[0], ins.Args[0].Value) {
					continue
				}
				*ins = ir.Instruction{
					Op:       "binary",
					Operator: "+",
					Dests:    append([]string{}, ins.Dests...),
					Args:     []ir.Operand{ins.Args[0], ir.Int("1")},
					Span:     ins.Span,
				}
				return true
			}
		}
	}
	return false
}

func hasAddZeroRule(block *ir.Block, dest, ref string) bool {
	for _, ins := range block.Instructions {
		if ins.Op != "binary" || ins.Operator != "+" || len(ins.Dests) != 1 || ins.Dests[0] != dest || len(ins.Args) != 2 {
			continue
		}
		a, b := ins.Args[0], ins.Args[1]
		if isZero(a) && b.Kind == "ref" && b.Value == ref {
			return true
		}
		if isZero(b) && a.Kind == "ref" && a.Value == ref {
			return true
		}
	}
	return false
}

func isZero(o ir.Operand) bool { return o.Kind == "int" && o.Value == "0" }

// Emit encodes a pair of straight-line IR blocks (the same block before and
// after an optimization) as SMT-LIB over Int and Bool. It returns ok=false for
// fragments containing calls, arrays or assert/assume, which are not supported.
func Emit(before, after *ir.Block, types map[string]ast.Type) (string, bool) {
	if before == nil || after == nil || types == nil {
		return "", false
	}
	inputSet := map[string]bool{}
	if !collectInputs(before, types, inputSet) || !collectInputs(after, types, inputSet) {
		return "", false
	}
	inputRefs := make([]string, 0, len(inputSet))
	for ref := range inputSet {
		inputRefs = append(inputRefs, ref)
	}
	sort.Strings(inputRefs)
	inputNames := map[string]string{}
	used := map[string]int{}
	for _, ref := range inputRefs {
		base := "in_" + sanitize(ref)
		used[base]++
		name := base
		if used[base] > 1 {
			name = fmt.Sprintf("%s_%d", base, used[base])
		}
		inputNames[ref] = name
	}

	beforeEnv, beforeDefs, ok := encodeBlock(before, types, inputNames, "before")
	if !ok {
		return "", false
	}
	afterEnv, afterDefs, ok := encodeBlock(after, types, inputNames, "after")
	if !ok {
		return "", false
	}

	var out strings.Builder
	out.WriteString("; translation validation: before vs after\n")
	out.WriteString("; theory: Int (mathematical integers, no int32 overflow) and Bool\n")
	out.WriteString("(set-logic ALL)\n")
	for _, ref := range inputRefs {
		sortName, _ := typeSort(types[ref])
		fmt.Fprintf(&out, "(declare-const %s %s)\n", inputNames[ref], sortName)
	}
	for _, line := range beforeDefs {
		out.WriteString(line)
		out.WriteByte('\n')
	}
	for _, line := range afterDefs {
		out.WriteString(line)
		out.WriteByte('\n')
	}

	common := make([]string, 0, len(beforeEnv))
	for name := range beforeEnv {
		if _, ok := afterEnv[name]; ok {
			common = append(common, name)
		}
	}
	sort.Strings(common)
	if len(common) == 0 {
		out.WriteString("(assert false) ; no common destinations to compare\n")
	}
	for _, name := range common {
		fmt.Fprintf(&out, "(assert (not (= %s %s)))\n", beforeEnv[name], afterEnv[name])
	}
	out.WriteString("(check-sat)\n")
	out.WriteString("(get-model)\n")
	return out.String(), true
}

func sanitize(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

func typeSort(t ast.Type) (string, bool) {
	switch t.Kind {
	case "int":
		return "Int", true
	case "bool":
		return "Bool", true
	default:
		return "", false
	}
}

func operandSort(o ir.Operand, types map[string]ast.Type) (string, bool) {
	switch o.Kind {
	case "int":
		return "Int", true
	case "bool":
		return "Bool", true
	case "ref":
		t, ok := types[o.Value]
		if !ok {
			return "", false
		}
		return typeSort(t)
	default:
		return "", false
	}
}

func instructionOK(ins ir.Instruction, types map[string]ast.Type) bool {
	if len(ins.Dests) != 1 {
		return false
	}
	destSort, ok := typeSort(types[ins.Dests[0]])
	if !ok {
		return false
	}
	switch ins.Op {
	case "move":
		if len(ins.Args) != 1 {
			return false
		}
		argSort, ok := operandSort(ins.Args[0], types)
		return ok && argSort == destSort
	case "unary":
		if len(ins.Args) != 1 {
			return false
		}
		argSort, ok := operandSort(ins.Args[0], types)
		if !ok {
			return false
		}
		switch ins.Operator {
		case "-":
			return argSort == "Int" && destSort == "Int"
		case "not":
			return argSort == "Bool" && destSort == "Bool"
		default:
			return false
		}
	case "binary":
		if len(ins.Args) != 2 {
			return false
		}
		leftSort, ok := operandSort(ins.Args[0], types)
		if !ok {
			return false
		}
		rightSort, ok := operandSort(ins.Args[1], types)
		if !ok {
			return false
		}
		switch ins.Operator {
		case "+", "-", "*", "/":
			return leftSort == "Int" && rightSort == "Int" && destSort == "Int"
		case "==", "!=":
			return leftSort == rightSort && destSort == "Bool"
		case "<", "<=", ">", ">=":
			return leftSort == "Int" && rightSort == "Int" && destSort == "Bool"
		case "and", "or", "->":
			return leftSort == "Bool" && rightSort == "Bool" && destSort == "Bool"
		default:
			return false
		}
	default:
		// Calls, length, index, update, assert, assume and other observable
		// fragments are not supported by this validation fragment.
		return false
	}
}

func collectInputs(block *ir.Block, types map[string]ast.Type, inputs map[string]bool) bool {
	assigned := map[string]bool{}
	for _, ins := range block.Instructions {
		if !instructionOK(ins, types) {
			return false
		}
		for _, arg := range ins.Args {
			if arg.Kind == "ref" && !assigned[arg.Value] {
				if _, ok := typeSort(types[arg.Value]); !ok {
					return false
				}
				inputs[arg.Value] = true
			}
		}
		for _, dest := range ins.Dests {
			assigned[dest] = true
		}
	}
	return true
}

func encodeBlock(block *ir.Block, types map[string]ast.Type, inputNames map[string]string, prefix string) (map[string]string, []string, bool) {
	env := map[string]string{}
	counts := map[string]int{}
	defs := make([]string, 0, len(block.Instructions))
	for _, ins := range block.Instructions {
		if !instructionOK(ins, types) {
			return nil, nil, false
		}
		expr, ok := encodeInstruction(ins, types, inputNames, env)
		if !ok {
			return nil, nil, false
		}
		dest := ins.Dests[0]
		base := prefix + "_" + sanitize(dest)
		counts[base]++
		id := base
		if counts[base] > 1 {
			id = fmt.Sprintf("%s_%d", base, counts[base])
		}
		sortName, ok := typeSort(types[dest])
		if !ok {
			return nil, nil, false
		}
		defs = append(defs, fmt.Sprintf("(define-fun %s () %s %s)", id, sortName, expr))
		env[dest] = id
	}
	return env, defs, true
}

func encodeInstruction(ins ir.Instruction, types map[string]ast.Type, inputNames map[string]string, env map[string]string) (string, bool) {
	switch ins.Op {
	case "move":
		return encodeOperand(ins.Args[0], types, inputNames, env)
	case "unary":
		arg, ok := encodeOperand(ins.Args[0], types, inputNames, env)
		if !ok {
			return "", false
		}
		switch ins.Operator {
		case "-":
			return "(- " + arg + ")", true
		case "not":
			return "(not " + arg + ")", true
		}
	case "binary":
		left, ok := encodeOperand(ins.Args[0], types, inputNames, env)
		if !ok {
			return "", false
		}
		right, ok := encodeOperand(ins.Args[1], types, inputNames, env)
		if !ok {
			return "", false
		}
		switch ins.Operator {
		case "+":
			return "(+ " + left + " " + right + ")", true
		case "-":
			return "(- " + left + " " + right + ")", true
		case "*":
			return "(* " + left + " " + right + ")", true
		case "/":
			return "(div " + left + " " + right + ")", true
		case "==":
			return "(= " + left + " " + right + ")", true
		case "!=":
			return "(not (= " + left + " " + right + "))", true
		case "<":
			return "(< " + left + " " + right + ")", true
		case "<=":
			return "(<= " + left + " " + right + ")", true
		case ">":
			return "(> " + left + " " + right + ")", true
		case ">=":
			return "(>= " + left + " " + right + ")", true
		case "and":
			return "(and " + left + " " + right + ")", true
		case "or":
			return "(or " + left + " " + right + ")", true
		case "->":
			return "(=> " + left + " " + right + ")", true
		}
	}
	return "", false
}

func encodeOperand(o ir.Operand, types map[string]ast.Type, inputNames map[string]string, env map[string]string) (string, bool) {
	switch o.Kind {
	case "int":
		if strings.HasPrefix(o.Value, "-") {
			if len(o.Value) == 1 {
				return "", false
			}
			return "(- " + o.Value[1:] + ")", true
		}
		if o.Value == "" {
			return "", false
		}
		return o.Value, true
	case "bool":
		if o.Value != "true" && o.Value != "false" {
			return "", false
		}
		return o.Value, true
	case "ref":
		if id, ok := env[o.Value]; ok {
			return id, true
		}
		if _, ok := typeSort(types[o.Value]); !ok {
			return "", false
		}
		if id, ok := inputNames[o.Value]; ok {
			return id, true
		}
		return "", false
	}
	return "", false
}
