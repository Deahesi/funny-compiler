package semantic_test

import (
	"fmt"
	"strings"
	"testing"

	"compiler/internal/ast"
)

func TestDeclarationVisibility(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"earlier function", "id(x: int) returns r: int { r = x; } f() returns r: int { r = id(1); }", nil},
		{"later function", "f() returns r: int { r = later(1); r = 0; } later(x: int) returns r: int { r = x; }", []string{`unknown function "later" (not declared before use)`}},
		{"earlier formula", "p(x: int) => x > 0 f() returns r: int { assert p(1); r = 0; }", nil},
		{"later formula", "f() returns r: int { assert p(1); r = 0; } p(x: int) => x > 0", []string{`unknown function "p" (not declared before use)`}},
		{"function self recursion", "f(x: int) returns r: int { if (x == 0) r = 0; else r = f(x - 1); }", nil},
		{"formula self recursion", "p(x: int) => x == 0 or p(x - 1)", nil},
		{"mutual recursion is not predeclared", "f() returns r: int { r = g(); r = 0; } g() returns r: int { r = f(); }", []string{`unknown function "g" (not declared before use)`}},
		{"same name is not an overload", "f(x: int) returns r: int { r = x; }\nf(x: bool) returns r: bool { r = x; }", []string{`duplicate declaration "f" (previous declaration at 1:1)`}},
		{"function formula collision", "p() => true\np() returns r: bool { r = true; }", []string{`duplicate declaration "p" (previous declaration at 1:1)`}},
		{"formula function collision", "p() returns r: bool { r = true; }\np() => true", []string{`duplicate declaration "p" (previous declaration at 1:1)`}},
		{"duplicate does not replace original signature", "f(x: int) returns r: int { r = x; }\nf(x: bool) returns r: bool { r = x; }\ng() returns r: int { r = f(true); r = 0; }", []string{`duplicate declaration "f" (previous declaration at 1:1)`, "argument to f: expected int, got bool"}},
		{"formula parameters cannot escape", "p(x: int) => x > 0 f() returns r: int { r = x; r = 0; }", []string{unknown("x")}},
		{"later formula cannot see earlier parameters", "p(x: int) => x > 0 q() => x > 0", []string{unknown("x")}},
		{"function is not a value", "id() returns r: int { r = 1; } f() returns r: int { r = id; r = 0; }", []string{`function "id" must be called; function values are not supported`}},
		{"formula is not a value", "p() => true f() returns r: int { assert p; r = 0; }", []string{`function "p" must be called; function values are not supported`}},
		{"no implicit local declaration", "f() returns r: int { x = 1; r = x; r = 0; }", []string{unknown("x"), unknown("x")}},
		{"locals do not leak to next declaration", "f() returns r: int uses x { x = 1; r = x; } g() returns r: int { r = x; r = 0; }", []string{unknown("x")}},
		{"cannot assign function", "p() => true f() returns r: int { p = true; r = 0; }", []string{`cannot assign to function "p"`}},
		{"parameter shadows callable", "p() => true f(p: int) returns r: int { r = p(); r = 0; }", []string{`"p" is not callable (type int)`}},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.input, tc.want...) })
	}
}

func TestParameterImmutability(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"scalar parameter", "f(x: int) returns r: int { x = 1; r = 0; }", []string{`cannot assign to parameter "x"`}},
		{"array parameter update", "f(a: int[]) returns r: int { a[0] = 1; r = 0; }", []string{`cannot assign to parameter "a"`}},
		{"array parameter nested update", "f(a: int[]) returns r: int { a[0][1] = 1; r = 0; }", []string{"updated array: expected int[], got int", `cannot assign to parameter "a"`}},
		{"copy then update is allowed", "f(a: int[]) returns r: int[] { r = a; r[0] = 1; }", nil},
		{"local copy of array parameter is writable", "f(a: int[]) returns r: int[] uses b: int[] { b = a; b[0] = 1; r = b; }", nil},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.input, tc.want...) })
	}
}

func TestDuplicateVariables(t *testing.T) {
	for _, tc := range []struct {
		name, header, body, duplicate string
		extra                         []string
	}{
		{"parameters", "f(x: int, x: bool) returns r: int", "r = x;", "x", nil},
		{"results", "f() returns r: int, r: int", "r = 1;", "r", nil},
		{"locals", "f() returns r: int uses x: int, x: int", "x = 1; r = x;", "x", nil},
		{"parameter result", "f(x: int) returns x: int", "x = 1;", "x", []string{`cannot assign to parameter "x"`}},
		{"parameter local", "f(x: int) returns r: int uses x: int", "r = x;", "x", nil},
		{"result local", "f() returns r: int uses r: int", "r = 1;", "r", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.header + " { " + tc.body + " }"
			start := strings.Index(input, tc.duplicate+":")
			want := append([]string{fmt.Sprintf("duplicate declaration %q (previous declaration at 1:%d)", tc.duplicate, start+1)}, tc.extra...)
			check(t, input, want...)
		})
	}
}

func TestContractsAndBooleanContexts(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"contracts have correct scope", "f(x: int) requires x >= 0 returns r: int ensures r >= x uses tmp { tmp = x; r = tmp; }", nil},
		{"contracts can call visible formulas", "p(x: int) => x >= 0 f(x: int) requires p(x) returns r: int ensures p(r) { r = x; }", nil},
		{"requires cannot see results", "f() requires r == 0 returns r: int { r = 0; }", []string{unknown("r")}},
		{"requires cannot see locals", "f() requires tmp == 0 returns r: int uses tmp { tmp = 0; r = tmp; }", []string{unknown("tmp")}},
		{"ensures cannot see locals", "f() returns r: int ensures tmp == r uses tmp { tmp = 0; r = tmp; }", []string{unknown("tmp")}},
		{"ensures does not initialize results", "f() returns r: int ensures r == 0 {}", []string{unassigned("r")}},
		{"formula must return bool", "p(x: int) => x + 1", []string{"formula body: expected bool, got int"}},
		{"formula cannot return array", "p(a: int[]) => a", []string{"formula body: expected bool, got int[]"}},
		{"requires must be bool", "f() requires 1 returns r: int { r = 0; }", []string{"requires: expected bool, got int"}},
		{"ensures must be bool", "f() returns r: int ensures r { r = 0; }", []string{"ensures: expected bool, got int"}},
		{"conditions and predicates", "f() returns r: int { if (1) {} while (2) invariant 3 {} assert 4; assume 5; r = 0; }", []string{"if condition: expected bool, got int", "while condition: expected bool, got int", "loop invariant: expected bool, got int", "assert: expected bool, got int", "assume: expected bool, got int"}},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.input, tc.want...) })
	}
}

func TestQuantifierScopes(t *testing.T) {
	for _, operator := range []string{"forall", "exists"} {
		t.Run(operator, func(t *testing.T) {
			for _, tc := range []struct {
				name, body string
				want       []string
			}{
				{"bound int initialized", "assert Q(i: int | i >= 0);", nil},
				{"bound bool initialized", "assert Q(b: bool | b or not b);", nil},
				{"bound array initialized", "assert Q(a: int[] | a[0] == 1);", nil},
				{"no escape", "assert Q(i: int | i == 0); assert i == 0;", []string{unknown("i")}},
				{"siblings do not share binding", "assert Q(i: int | true) and i == 0;", []string{unknown("i")}},
				{"body must be bool", "assert Q(i: int | i + 1);", []string{"quantifier body: expected bool, got int"}},
				{"nested shadow changes type only inside", "assert Q(i: int | Q(i: bool | i) and i >= 0);", nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					check(t, "f() returns r: int { "+strings.ReplaceAll(tc.body, "Q(", operator+"(")+" r = 0; }", tc.want...)
				})
			}
			check(t, "f(x: int) returns r: int uses y: int { assert "+operator+"(x: bool | x); r = x; assert "+operator+"(y: bool | y); assert y == 0; }", uninitialized("y"))
			check(t, "f() returns r: int { assert "+operator+"(r: int | r == 0); }", unassigned("r"))
		})
	}
}

func TestDefiniteInitialization(t *testing.T) {
	for _, tc := range []struct {
		name, locals, body string
		want               []string
	}{
		{"parameters initialized", "", "r = x;", nil},
		{"result read before write", "", "r = r + 1;", []string{uninitialized("r"), unassigned("r")}},
		{"typed local uninitialized", "uses y: int", "r = y; r = 0;", []string{uninitialized("y")}},
		{"untyped read is not inference", "uses y", "r = y; r = 0;", []string{uninitialized("y"), unresolved("y")}},
		{"both branches", "uses y", "if (b) y = 1; else y = 2; r = y;", nil},
		{"missing else", "uses y", "if (b) y = 1; r = y; r = 0;", []string{uninitialized("y")}},
		{"else reads entry state", "uses y", "if (b) y = 1; else r = y; r = 0;", []string{uninitialized("y")}},
		{"nested complete branches", "", "if (b) { if (b) r = 1; else r = 2; } else r = 3;", nil},
		{"nested incomplete branch", "", "if (b) { if (b) r = 1; } else r = 3;", []string{unassigned("r")}},
		{"loop does not establish initialization", "uses y", "while (b) y = 1; r = y; r = 0;", []string{uninitialized("y")}},
		{"loop result not guaranteed", "", "while (b) r = 1;", []string{unassigned("r")}},
		{"loop condition sees entry state", "uses y: int", "while (y > 0) y = 1; r = 0;", []string{uninitialized("y")}},
		{"invalid assignment preserves previous initialization", "uses y: int", "y = 1; y = true; r = y;", []string{"assignment to y: expected int, got bool"}},
		{"predicates do not initialize locals", "uses y: int", "assume y == 0; r = y; r = 0;", []string{uninitialized("y"), uninitialized("y")}},
		{"loop body sequential assignments", "uses y", "while (b) { y = 1; r = y; } r = 0;", nil},
		{"invariant sees entry state", "uses y: int", "while (b) invariant y >= 0 { y = 1; } r = 0;", []string{uninitialized("y")}},
		{"initialized before loop", "uses y", "y = 1; while (b) y = y + 1; r = y;", nil},
		{"initialization survives branches", "uses y", "y = 1; if (b) y = 2; r = y;", nil},
		{"wrong type does not initialize", "uses y: int", "y = true; r = y; r = 0;", []string{"assignment to y: expected int, got bool", uninitialized("y")}},
		{"failed RHS does not initialize", "uses y: int", "y = missing; r = y; r = 0;", []string{unknown("missing"), uninitialized("y")}},
		{"assume does not assign result", "", "assume false;", []string{unassigned("r")}},
		{"blocks propagate state", "uses y", "{ y = 1; } { r = y; }", nil},
		{"all results checked", "", "", []string{unassigned("r")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, "f(x: int, b: bool) returns r: int "+tc.locals+" { "+tc.body+" }", tc.want...)
		})
	}
	check(t, "f(b: bool) returns x: int, y: bool { if (b) { x = 1; y = true; } else x = 2; }", unassigned("y"))
	check(t, "f() returns x: int, y: bool {}", unassigned("x"), unassigned("y"))
}

func TestLocalInference(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantType   ast.Type
		want       []string
	}{
		{"int", "v = x + 1;", ast.IntType, nil},
		{"bool", "v = x > 0;", ast.BoolType, nil},
		{"array", "v = a;", ast.IntArrayType, nil},
		{"first type wins", "v = 1; v = true;", ast.IntType, []string{"assignment to v: expected int, got bool"}},
		{"bool cannot become int", "v = true; v = 1;", ast.BoolType, []string{"assignment to v: expected bool, got int"}},
		{"array cannot become int", "v = a; v = 1;", ast.IntArrayType, []string{"assignment to v: expected int[], got int"}},
		{"invalid RHS then valid", "v = true + 1; v = false;", ast.BoolType, []string{"left operand of +: expected int, got bool"}},
		{"unknown RHS then valid", "v = missing; v = a;", ast.IntArrayType, []string{unknown("missing")}},
		{"self reference then valid", "v = v + 1; v = true;", ast.BoolType, []string{uninitialized("v")}},
		{"all invalid", "v = true + 1;", ast.UnknownType, []string{"left operand of +: expected int, got bool", unresolved("v")}},
		{"never assigned", "", ast.UnknownType, []string{unresolved("v")}},
		{"invalid arity does not bind", "v = id(); v = false;", ast.BoolType, []string{`call to "id" expects 1 argument(s), got 0`}},
		{"branch source order fixes type", "if (b) v = 1; else v = false;", ast.IntType, []string{"assignment to v: expected int, got bool"}},
		{"loop fixes type but not initialization", "while (b) v = 1; v = false;", ast.IntType, []string{"assignment to v: expected int, got bool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := check(t, "id(x: int) returns r: int { r = x; } f(x: int, b: bool, a: int[]) returns r: int uses v { "+tc.body+" r = 0; }", tc.want...)
			local := function(t, program).Locals[0]
			if local.Type != "" {
				t.Errorf("inference rewrote source type: %q", local.Type)
			}
			requireType(t, local.ResolvedType, tc.wantType)
		})
	}
}
