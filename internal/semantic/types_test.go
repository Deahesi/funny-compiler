package semantic_test

import (
	"fmt"
	"testing"

	"compiler/internal/ast"
	"compiler/internal/semantic"
)

func TestOnlySupportedArrayAnnotations(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"function parameter", "f(a: bool[]) returns r: int { r = 0; }", []string{`unsupported type "bool[]" for "a"`}},
		{"formula parameter", "p(a: bool[]) => true", []string{`unsupported type "bool[]" for "a"`}},
		{"result", "f() returns r: bool[] { r = true; }", []string{`unsupported type "bool[]" for "r"`, unassigned("r")}},
		{"local", "f() returns r: int uses a: bool[] { r = 0; }", []string{`unsupported type "bool[]" for "a"`}},
		{"quantified variable", "p() => forall(a: bool[] | true)", []string{`unsupported type "bool[]" for "a"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := check(t, tc.input, tc.want...)
			walkProgram(t, program, func(e ast.Expression) {
				if e.GetType() == nil {
					t.Errorf("unannotated %T", e)
				}
			}, func(v ast.Variable) {
				if v.Type == "bool[]" {
					requireType(t, v.ResolvedType, ast.ErrorType)
				}
			})
		})
	}
}

// The parser requires explicit signature types and cannot spell most invalid
// types. Exercise the semantic API directly for those annotation failure paths,
// retaining valid expressions/statements and the original source spans.
func TestSemanticSignatureAnnotationValidation(t *testing.T) {
	for _, location := range []string{"parameter", "result", "formula parameter", "quantifier"} {
		for _, annotation := range []string{"", "string", "func", "int[][]"} {
			t.Run(fmt.Sprintf("%s/type=%q", location, annotation), func(t *testing.T) {
				input := "f(x: int) returns r: int { r = 0; }"
				if location == "formula parameter" {
					input = "p(x: int) => true"
				}
				if location == "quantifier" {
					input = "p() => forall(x: int | true)"
				}
				program := parse(t, input)
				var variable *ast.Variable
				switch location {
				case "parameter":
					variable = &function(t, program).Parameters[0]
				case "result":
					variable = &function(t, program).Returns[0]
				case "formula parameter":
					variable = &as[*ast.Formula](t, program.Declarations[0]).Parameters[0]
				case "quantifier":
					variable = &as[*ast.Quantifier](t, as[*ast.Formula](t, program.Declarations[0]).Body).Variable
				}
				variable.Type = annotation
				message := fmt.Sprintf("unsupported type %q for %q", annotation, variable.Name)
				if annotation == "" {
					message = fmt.Sprintf("explicit type required for %q", variable.Name)
				}
				want := []string{message}
				if location == "result" {
					want = append(want, unassigned("r"))
				}
				requireMessages(t, input, semantic.Check(program), want)
				requireType(t, variable.ResolvedType, ast.ErrorType)
				if variable.Type != annotation {
					t.Errorf("source annotation rewritten: %q", variable.Type)
				}
			})
		}
	}
}

func TestAssignmentTypeMatrix(t *testing.T) {
	for _, target := range []struct{ name, typ string }{{"i", "int"}, {"b", "bool"}, {"a", "int[]"}} {
		for _, value := range []struct{ expression, typ string }{{"1", "int"}, {"true", "bool"}, {"input", "int[]"}} {
			t.Run(target.typ+"<-"+value.typ, func(t *testing.T) {
				var want []string
				if target.typ != value.typ {
					want = []string{fmt.Sprintf("assignment to %s: expected %s, got %s", target.name, target.typ, value.typ)}
				}
				check(t, "f(input: int[]) returns r: int uses i: int, b: bool, a: int[] { "+target.name+" = "+value.expression+"; r = 0; }", want...)
			})
		}
	}
}

func TestInferenceRequiresAnEntirelyValidExpression(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		want             []string
	}{
		{"group", "(true + 1)", []string{"left operand of +: expected int, got bool"}},
		{"nested binary", "(true + 1) * 2", []string{"left operand of +: expected int, got bool"}},
		{"unary", "-true", []string{"operand of -: expected int, got bool"}},
		{"index", "a[true]", []string{"array index: expected int, got bool"}},
		{"call", "id(true)", []string{"argument to id: expected int, got bool"}},
		{"quantifier", "forall(i: int | 1)", []string{"quantifier body: expected bool, got int"}},
		{"function value", "id", []string{`function "id" must be called; function values are not supported`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := check(t, callDeclarations+"f(a: int[]) returns r: int uses v { v = "+tc.expression+"; v = false; r = 0; }", tc.want...)
			f := function(t, program)
			requireType(t, f.Locals[0].ResolvedType, ast.BoolType)
			requireType(t, as[*ast.Assignment](t, statements(t, f)[0]).Value.GetType(), ast.ErrorType)
		})
	}
}
