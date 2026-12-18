package semantic_test

import (
	"fmt"
	"testing"

	"compiler/internal/ast"
)

// These matrices encode the language's operand rules, including rejection of
// implicit int/bool conversions and array equality, not just sample programs.
func TestBinaryOperandMatrix(t *testing.T) {
	operands := []struct{ expression, typ string }{{"i", "int"}, {"b", "bool"}, {"a", "int[]"}}
	for _, operator := range []string{"+", "-", "*", "/", "<", "<=", ">", ">=", "and", "or", "->", "==", "!="} {
		for _, left := range operands {
			for _, right := range operands {
				t.Run(fmt.Sprintf("%s/%s/%s", operator, left.typ, right.typ), func(t *testing.T) {
					var want []string
					result := ast.BoolType
					switch operator {
					case "==", "!=":
						if left.typ == "int[]" {
							want = append(want, fmt.Sprintf("operator %s requires int or bool operands, got int[]", operator))
						} else if left.typ != right.typ {
							want = append(want, fmt.Sprintf("right operand of %s: expected %s, got %s", operator, left.typ, right.typ))
						}
					default:
						required := "int"
						if operator == "and" || operator == "or" || operator == "->" {
							required = "bool"
						}
						if operator == "+" || operator == "-" || operator == "*" || operator == "/" {
							result = ast.IntType
						}
						if left.typ != required {
							want = append(want, fmt.Sprintf("left operand of %s: expected %s, got %s", operator, required, left.typ))
						}
						if right.typ != required {
							want = append(want, fmt.Sprintf("right operand of %s: expected %s, got %s", operator, required, right.typ))
						}
					}
					if len(want) != 0 {
						want = append(want, unresolved("v"))
						result = ast.ErrorType
					}
					program := check(t, "f(i: int, b: bool, a: int[]) returns r: int uses v { v = "+left.expression+" "+operator+" "+right.expression+"; r = 0; }", want...)
					assignment := as[*ast.Assignment](t, statements(t, function(t, program))[0])
					requireType(t, assignment.Value.GetType(), result)
				})
			}
		}
	}
}

func TestUnaryOperandMatrix(t *testing.T) {
	for _, operator := range []string{"-", "not"} {
		for _, operand := range []struct{ expression, typ string }{{"i", "int"}, {"b", "bool"}, {"a", "int[]"}} {
			t.Run(operator+"/"+operand.typ, func(t *testing.T) {
				wantType := ast.IntType
				if operator == "not" {
					wantType = ast.BoolType
				}
				var want []string
				if operand.typ != wantType.Kind {
					want = []string{fmt.Sprintf("operand of %s: expected %s, got %s", operator, wantType.Kind, operand.typ), unresolved("v")}
					wantType = ast.ErrorType
				}
				program := check(t, "f(i: int, b: bool, a: int[]) returns r: int uses v { v = "+operator+" "+operand.expression+"; r = 0; }", want...)
				value := as[*ast.Assignment](t, statements(t, function(t, program))[0]).Value
				requireType(t, value.GetType(), wantType)
			})
		}
	}
}

func TestArrays(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"index", "r = a[i];", nil},
		{"copy and update", "copy = a; copy[i] = i + 1; r = copy[i];", nil},
		{"index scalar", "r = i[0]; r = 0;", []string{"indexed expression: expected int[], got int"}},
		{"index bool", "r = b[0]; r = 0;", []string{"indexed expression: expected int[], got bool"}},
		{"bool index", "r = a[b]; r = 0;", []string{"array index: expected int, got bool"}},
		{"array index", "r = a[a]; r = 0;", []string{"array index: expected int, got int[]"}},
		{"not multidimensional", "r = a[0][1]; r = 0;", []string{"indexed expression: expected int[], got int"}},
		{"update wrong base", "i[0] = 1; r = 0;", []string{"updated array: expected int[], got int", `cannot assign to parameter "i"`}},
		{"update wrong index", "a[b] = 1; r = 0;", []string{"array index: expected int, got bool", `cannot assign to parameter "a"`}},
		{"update wrong value", "a[0] = b; r = 0;", []string{"array element: expected int, got bool", `cannot assign to parameter "a"`}},
		{"update all operands checked", "i[b] = a; r = 0;", []string{"updated array: expected int[], got int", "array index: expected int, got bool", "array element: expected int, got int[]", `cannot assign to parameter "i"`}},
		{"update reads old array", "copy[0] = 1; r = 0;", nil},
		{"unknown update children", "missing[unknown] = absent; r = 0;", []string{unknown("missing"), unknown("unknown"), unknown("absent"), unknown("missing")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, "f(a: int[], i: int, b: bool) returns r: int uses copy: int[] { "+tc.body+" }", tc.want...)
		})
	}
}

func TestLengthBuiltin(t *testing.T) {
	for _, tc := range []struct {
		name, declarations, body string
		want                     []string
	}{
		{"array", "", "r = length(a);", nil},
		{"scalar argument", "", "r = length(i); r = 0;", []string{"length expects 1 array argument"}},
		{"wrong arity", "", "r = length(a, i); r = 0;", []string{`call to "length" expects 1 argument(s), got 2`}},
		{"user function", "length(x: int) returns r: int { r = x; }", "r = length(i);", nil},
		{"user function has priority", "length(x: int) returns r: int { r = x; }", "r = length(a); r = 0;", []string{"argument to length: expected int, got int[]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := check(t, tc.declarations+"f(a: int[], i: int, b: bool) returns r: int { "+tc.body+" }", tc.want...)
			if tc.name == "array" {
				value := as[*ast.Assignment](t, statements(t, function(t, program))[0]).Value
				requireType(t, value.GetType(), ast.IntType)
			}
		})
	}
}

const callDeclarations = `
id(x: int) returns r: int { r = x; }
pred(b: bool) => b
pair(x: int) returns first: int, second: bool { first = x; second = true; }
copy(a: int[]) returns r: int[] { r = a; }
`

func TestCallsAndTupleAssignments(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"single result", "r = id(1);", nil},
		{"formula returns bool", "y = pred(true); assert y; r = 0;", nil},
		{"array parameter and return", "a = copy(input); r = a[0];", nil},
		{"multiple returns", "x,y = pair(1); assert y; r = x;", nil},
		{"multiple results to parameters", "r,b = pair(1);", []string{`cannot assign to parameter "b"`}},
		{"too few arguments", "r = id(); r = 0;", []string{`call to "id" expects 1 argument(s), got 0`}},
		{"too many arguments", "r = id(1, 2); r = 0;", []string{`call to "id" expects 1 argument(s), got 2`}},
		{"wrong int argument", "r = id(true); r = 0;", []string{"argument to id: expected int, got bool"}},
		{"wrong bool argument", "assert pred(1); r = 0;", []string{"argument to pred: expected bool, got int"}},
		{"wrong array argument", "a = copy(1); r = 0;", []string{"argument to copy: expected int[], got int"}},
		{"not callable", "r = b(1); r = 0;", []string{`"b" is not callable (type bool)`}},
		{"not a bool cast", "r = bool(1); r = 0;", []string{`unknown function "bool" (not declared before use)`}},
		{"arity mismatch still checks args", "r = id(true, missing); r = 0;", []string{unknown("missing"), `call to "id" expects 1 argument(s), got 2`, "argument to id: expected int, got bool"}},
		{"unknown function still checks args", "r = absent(missing, unknown); r = 0;", []string{unknown("missing"), unknown("unknown"), `unknown function "absent" (not declared before use)`}},
		{"noncallable still checks args", "r = b(missing); r = 0;", []string{unknown("missing"), `"b" is not callable (type bool)`}},
		{"nested calls", "r = id(id(1));", nil},
		{"tuple to scalar", "r = pair(1); r = 0;", []string{"assignment expects 1 value(s), got 2"}},
		{"scalar to tuple targets", "r,b = id(1); r = 0;", []string{"assignment expects 2 value(s), got 1", `cannot assign to parameter "b"`}},
		{"too many tuple targets", "r,b,z = pair(1); r = 0;", []string{"assignment expects 3 value(s), got 2", `cannot assign to parameter "b"`}},
		{"tuple element mismatch", "b,r = pair(1); r = 0;", []string{`cannot assign to parameter "b"`, "assignment to r: expected int, got bool"}},
		{"tuple is not an argument", "r = id(pair(1)); r = 0;", []string{"argument to id: expected int, got (int, bool)"}},
		{"tuple is not arithmetic", "r = pair(1) + 1; r = 0;", []string{"left operand of +: expected int, got (int, bool)"}},
		{"tuple is not predicate", "assert pair(1); r = 0;", []string{"assert: expected bool, got (int, bool)"}},
		{"tuple is not equality operand", "assert pair(1) == pair(1); r = 0;", []string{"operator == requires int or bool operands, got (int, bool)"}},
		{"duplicate target", "r,r = pair(1); r = 0;", []string{`duplicate assignment target "r"`}},
		{"unknown targets all checked", "missing,unknown = pair(1); r = 0;", []string{unknown("missing"), unknown("unknown")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Typed scratch variables isolate call diagnostics from unresolved locals.
			check(t, callDeclarations+"f(input: int[], b: bool) returns r: int uses x: int, y: bool, a: int[], z: int { "+tc.body+" }", tc.want...)
		})
	}
}

func TestTupleInferenceAndInitialization(t *testing.T) {
	program := check(t, callDeclarations+"f() returns r: int uses x,y { x,y = pair(1); assert y; r = x; }")
	locals := function(t, program).Locals
	requireType(t, locals[0].ResolvedType, ast.IntType)
	requireType(t, locals[1].ResolvedType, ast.BoolType)
	value := as[*ast.Assignment](t, statements(t, function(t, program))[0]).Value
	requireType(t, value.GetType(), ast.Type{Kind: "tuple", Elements: []ast.Type{ast.IntType, ast.BoolType}})

	check(t, callDeclarations+"f() returns r: int uses x,y { x,y = pair(true); r = 0; }",
		"argument to pair: expected int, got bool", unresolved("x"), unresolved("y"))
	check(t, callDeclarations+"f() returns r: int uses x { x = pair(1); r = 0; }",
		"assignment expects 1 value(s), got 2", unresolved("x"))
	check(t, callDeclarations+"f() returns r: int uses x,y { x,y = pair(missing); x,y = pair(1); r = x; assert y; }", unknown("missing"))
	check(t, callDeclarations+"f(b: bool) returns r: int uses x,y { if (b) x,y = pair(1); r = x; assert y; r = 0; }",
		uninitialized("x"), uninitialized("y"))
}

func TestErrorsInAllChildrenAccumulate(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		want             []string
	}{
		{"binary", "left + right", []string{unknown("left"), unknown("right")}},
		{"group", "(left + right)", []string{unknown("left"), unknown("right")}},
		{"unary", "-missing", []string{unknown("missing")}},
		{"index", "left[right]", []string{unknown("left"), unknown("right")}},
		{"call", "id(left, right)", []string{unknown("left"), unknown("right"), `call to "id" expects 1 argument(s), got 2`}},
		{"quantifier", "forall(i: int | left and right)", []string{unknown("left"), unknown("right")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := append(append([]string{}, tc.want...), unknown("later"), unresolved("v"))
			program := check(t, callDeclarations+"f() returns r: int uses v { v = "+tc.expression+"; r = later; r = 0; }", want...)
			value := as[*ast.Assignment](t, statements(t, function(t, program))[0]).Value
			requireType(t, value.GetType(), ast.ErrorType)
		})
	}
}
