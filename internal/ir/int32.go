package ir

import "strconv"

const (
	minInt32 = -1 << 31
	maxInt32 = 1<<31 - 1
)

func parseInt32(s string) (int32, bool) {
	v, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(v), true
}

func formatInt32(v int32) string { return strconv.FormatInt(int64(v), 10) }

func fitInt32(v int64) (int32, bool) {
	if v < minInt32 || v > maxInt32 {
		return 0, false
	}
	return int32(v), true
}

func applyInt32(op string, a, b int32) (int32, string) {
	var r int64
	switch op {
	case "+":
		r = int64(a) + int64(b)
	case "-":
		r = int64(a) - int64(b)
	case "*":
		r = int64(a) * int64(b)
	case "/":
		if b == 0 {
			return 0, "division by zero"
		}
		if a == minInt32 && b == -1 {
			return 0, "integer overflow"
		}
		return a / b, ""
	default:
		return 0, "invalid operator"
	}
	v, ok := fitInt32(r)
	if !ok {
		return 0, "integer overflow"
	}
	return v, ""
}

// evalUnary returns the folded operand, a runtime trap message, or ok=false
// when the operands are not valid constants for the operation.
func evalUnary(op string, a Operand) (Operand, string, bool) {
	switch op {
	case "not":
		if a.Kind == "bool" && (a.Value == "true" || a.Value == "false") {
			return Bool(a.Value != "true"), "", true
		}
	case "-":
		if a.Kind == "int" {
			x, ok := parseInt32(a.Value)
			if !ok {
				return Operand{}, "", false
			}
			if x == minInt32 {
				return Operand{}, "integer overflow", true
			}
			return Int(formatInt32(-x)), "", true
		}
	}
	return Operand{}, "", false
}

// evalBinary returns the folded operand, a runtime trap message, or ok=false
// when the operands are not valid constants for the operation.
func evalBinary(op string, a, b Operand) (Operand, string, bool) {
	if a.Kind == "bool" && b.Kind == "bool" {
		if (a.Value != "true" && a.Value != "false") || (b.Value != "true" && b.Value != "false") {
			return Operand{}, "", false
		}
		x, y := a.Value == "true", b.Value == "true"
		switch op {
		case "and":
			return Bool(x && y), "", true
		case "or":
			return Bool(x || y), "", true
		case "->":
			return Bool(!x || y), "", true
		case "==":
			return Bool(x == y), "", true
		case "!=":
			return Bool(x != y), "", true
		}
		return Operand{}, "", false
	}
	if a.Kind != "int" || b.Kind != "int" {
		return Operand{}, "", false
	}
	x, ok := parseInt32(a.Value)
	if !ok {
		return Operand{}, "", false
	}
	y, ok := parseInt32(b.Value)
	if !ok {
		return Operand{}, "", false
	}
	switch op {
	case "==":
		return Bool(x == y), "", true
	case "!=":
		return Bool(x != y), "", true
	case "<":
		return Bool(x < y), "", true
	case "<=":
		return Bool(x <= y), "", true
	case ">":
		return Bool(x > y), "", true
	case ">=":
		return Bool(x >= y), "", true
	case "+", "-", "*", "/":
		v, trap := applyInt32(op, x, y)
		if trap != "" {
			return Operand{}, trap, true
		}
		return Int(formatInt32(v)), "", true
	}
	return Operand{}, "", false
}
