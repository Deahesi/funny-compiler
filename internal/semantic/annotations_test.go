package semantic_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"compiler/internal/ast"
	"compiler/internal/semantic"
)

func walkExpression(t testing.TB, e ast.Expression, visit func(ast.Expression), variable func(ast.Variable)) {
	t.Helper()
	if e == nil {
		t.Fatal("nil expression in syntactically valid program")
	}
	visit(e)
	switch n := e.(type) {
	case *ast.Identifier, *ast.Integer, *ast.Boolean:
	case *ast.Unary:
		walkExpression(t, n.Operand, visit, variable)
	case *ast.Binary:
		walkExpression(t, n.Left, visit, variable)
		walkExpression(t, n.Right, visit, variable)
	case *ast.Group:
		walkExpression(t, n.Expression, visit, variable)
	case *ast.Call:
		for _, argument := range n.Arguments {
			walkExpression(t, argument, visit, variable)
		}
	case *ast.Index:
		walkExpression(t, n.Array, visit, variable)
		walkExpression(t, n.Index, visit, variable)
	case *ast.ArrayUpdate:
		walkExpression(t, n.Array, visit, variable)
		walkExpression(t, n.Index, visit, variable)
		walkExpression(t, n.Value, visit, variable)
	case *ast.Quantifier:
		variable(n.Variable)
		walkExpression(t, n.Body, visit, variable)
	default:
		t.Fatalf("walker missing expression kind %T", e)
	}
}

func walkStatement(t testing.TB, statement ast.Statement, visit func(ast.Expression), variable func(ast.Variable)) {
	t.Helper()
	expression := func(e ast.Expression) { walkExpression(t, e, visit, variable) }
	switch n := statement.(type) {
	case *ast.Block:
		for _, child := range n.Statements {
			walkStatement(t, child, visit, variable)
		}
	case *ast.Assignment:
		for _, target := range n.Targets {
			expression(target)
		}
		expression(n.Value)
	case *ast.If:
		expression(n.Condition)
		walkStatement(t, n.Then, visit, variable)
		if n.Else != nil {
			walkStatement(t, n.Else, visit, variable)
		}
	case *ast.While:
		expression(n.Condition)
		expression(n.Invariant)
		walkStatement(t, n.Body, visit, variable)
	case *ast.Assert:
		expression(n.Predicate)
	case *ast.Assume:
		expression(n.Predicate)
	default:
		t.Fatalf("walker missing statement kind %T", statement)
	}
}

func walkProgram(t testing.TB, program *ast.Program, visit func(ast.Expression), variable func(ast.Variable)) {
	t.Helper()
	for _, declaration := range program.Declarations {
		switch n := declaration.(type) {
		case *ast.Function:
			for _, list := range [][]ast.Variable{n.Parameters, n.Returns, n.Locals} {
				for _, v := range list {
					variable(v)
				}
			}
			walkExpression(t, n.Requires, visit, variable)
			walkExpression(t, n.Ensures, visit, variable)
			walkStatement(t, n.Body, visit, variable)
		case *ast.Formula:
			for _, v := range n.Parameters {
				variable(v)
			}
			walkExpression(t, n.Body, visit, variable)
		default:
			t.Fatalf("walker missing declaration kind %T", declaration)
		}
	}
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.funny")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) < 2 {
		t.Fatal("missing positive/negative semantic fixtures")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			name := filepath.Base(path)
			var want []string
			if err := json.Unmarshal([]byte(fixture(t, strings.TrimSuffix(name, ".funny")+".diagnostics.json")), &want); err != nil {
				t.Fatal(err)
			}
			if want == nil {
				t.Fatal("expected diagnostics must be a JSON array")
			}
			check(t, fixture(t, name), want...)
		})
	}
}

func TestAllExpressionKindsAndStructuralAnnotations(t *testing.T) {
	program := check(t, fixture(t, "features.funny"))
	types := map[string]ast.Type{
		"x": ast.IntType, "i": ast.IntType, "j": ast.IntType, "n": ast.IntType,
		"count": ast.IntType, "tmp": ast.IntType,
		"b": ast.BoolType, "flag": ast.BoolType, "ok": ast.BoolType,
		"a": ast.IntArrayType, "buffer": ast.IntArrayType, "out": ast.IntArrayType,
	}
	tuple := ast.Type{Kind: "tuple", Elements: []ast.Type{ast.IntType, ast.BoolType}}
	var expected func(ast.Expression) ast.Type
	expected = func(e ast.Expression) ast.Type {
		switch n := e.(type) {
		case *ast.Integer, *ast.Index:
			return ast.IntType
		case *ast.Boolean, *ast.Quantifier:
			return ast.BoolType
		case *ast.Identifier:
			typ, ok := types[n.Name]
			if !ok {
				t.Fatalf("fixture has unaccounted identifier %q", n.Name)
			}
			return typ
		case *ast.Group:
			return expected(n.Expression)
		case *ast.ArrayUpdate:
			return ast.IntArrayType
		case *ast.Call:
			if n.Name == "pair" {
				return tuple
			}
			if n.Name == "positive" {
				return ast.BoolType
			}
		case *ast.Unary:
			if n.Operator == "not" {
				return ast.BoolType
			}
			return ast.IntType
		case *ast.Binary:
			switch n.Operator {
			case "+", "-", "*", "/":
				return ast.IntType
			}
			return ast.BoolType
		}
		t.Fatalf("fixture has unaccounted expression %T", e)
		return ast.ErrorType
	}
	seen := map[string]int{}
	walkProgram(t, program, func(e ast.Expression) {
		seen[fmt.Sprintf("%T", e)]++
		requireType(t, e.GetType(), expected(e))
	}, func(v ast.Variable) {
		want, ok := types[v.Name]
		if !ok {
			t.Fatalf("fixture has unaccounted variable %q", v.Name)
		}
		requireType(t, v.ResolvedType, want)
	})
	for _, kind := range []string{"Identifier", "Integer", "Boolean", "Unary", "Binary", "Group", "Call", "Index", "ArrayUpdate", "Quantifier"} {
		if seen["*ast."+kind] == 0 {
			t.Errorf("fixture does not exercise %s", kind)
		}
	}
	positive := as[*ast.Formula](t, program.Declarations[0])
	requireType(t, positive.GetType(), ast.Type{Kind: "func", Parameters: []ast.Type{ast.IntType}, Results: []ast.Type{ast.BoolType}})
	pair := as[*ast.Function](t, program.Declarations[1])
	requireType(t, pair.GetType(), ast.Type{Kind: "func", Parameters: []ast.Type{ast.IntType}, Results: []ast.Type{ast.IntType, ast.BoolType}})
	f := function(t, program)
	requireType(t, f.GetType(), ast.Type{Kind: "func", Parameters: []ast.Type{ast.IntType, ast.BoolType, ast.IntArrayType}, Results: []ast.Type{ast.IntType, ast.BoolType, ast.IntArrayType}})
	for i, want := range []string{"", "", "", "int"} {
		if got := f.Locals[i].Type; got != want {
			t.Errorf("local %d source type = %q, want %q", i, got, want)
		}
	}
}

func TestInvalidTreesAreFullyAnnotated(t *testing.T) {
	input := callDeclarations + `f(a: int[]) returns r: int uses v {
    v = (not missing) + id(left, right);
    a[unknown] = absent;
    assert forall(i: int | i + true);
    r = 0;
}`
	program := check(t, input,
		unknown("missing"), unknown("left"), unknown("right"), `call to "id" expects 1 argument(s), got 2`,
		unknown("unknown"), unknown("absent"), `cannot assign to parameter "a"`, "right operand of +: expected int, got bool", unresolved("v"))
	walkProgram(t, program, func(e ast.Expression) {
		if e.GetType() == nil {
			t.Errorf("unannotated %T at %+v", e, e.GetSpan())
		}
	}, func(v ast.Variable) {
		if v.ResolvedType == nil {
			t.Errorf("unannotated variable %q", v.Name)
		}
	})
	body := statements(t, function(t, program))
	for _, index := range []int{0, 1} {
		requireType(t, as[*ast.Assignment](t, body[index]).Value.GetType(), ast.ErrorType)
	}
	requireType(t, as[*ast.Assert](t, body[2]).Predicate.GetType(), ast.ErrorType)
}

func jsonBytes(t testing.TB, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Remove only semantic fields. Variable.Type, spans, synthetic markers, names,
// operators, statement ordering and every other source field remain observable.
func syntaxJSON(t testing.TB, program *ast.Program) []byte {
	t.Helper()
	var value any
	if err := json.Unmarshal(jsonBytes(t, program), &value); err != nil {
		t.Fatal(err)
	}
	var strip func(any)
	strip = func(value any) {
		switch n := value.(type) {
		case map[string]any:
			if _, node := n["kind"]; node {
				delete(n, "type")
			}
			delete(n, "resolvedType")
			for _, child := range n {
				strip(child)
			}
		case []any:
			for _, child := range n {
				strip(child)
			}
		}
	}
	strip(value)
	return jsonBytes(t, value)
}

func TestRecheckDeterminismAndSyntaxPreservation(t *testing.T) {
	for _, input := range []string{
		fixture(t, "features.funny"), fixture(t, "errors.funny"),
		"f() returns r: int uses v { v = true + 1; v = false; r = 0; }",
		"f(b: bool) returns r: int uses v { if (b) v = 1; else v = false; r = 0; }",
	} {
		t.Run(fmt.Sprintf("source-length=%d", len(input)), func(t *testing.T) {
			program := parse(t, input)
			before := syntaxJSON(t, program)
			first := semantic.Check(program)
			typed := jsonBytes(t, program)
			if !bytes.Equal(syntaxJSON(t, program), before) {
				t.Error("Check changed source AST fields")
			}
			// Interleave a different tree so package-level leaked state is visible.
			other := parse(t, "other() returns r: int { r = missing; }")
			semantic.Check(other)
			for i := 0; i < 3; i++ {
				if got := semantic.Check(program); !reflect.DeepEqual(got, first) {
					t.Errorf("check %d diagnostics = %+v, want %+v", i+2, got, first)
				}
				if got := jsonBytes(t, program); !bytes.Equal(got, typed) {
					t.Errorf("check %d changed typed AST", i+2)
				}
			}
			fresh := parse(t, input)
			if got := semantic.Check(fresh); !reflect.DeepEqual(got, first) {
				t.Errorf("fresh parse diagnostics = %+v, want %+v", got, first)
			}
			if !bytes.Equal(jsonBytes(t, fresh), typed) {
				t.Error("fresh parse/check produced a different typed AST")
			}
		})
	}
}

func TestRecheckRecomputesRatherThanTrustingOldAnnotations(t *testing.T) {
	program := check(t, "f() returns r: int uses v { v = 1; r = 0; }")
	f := function(t, program)
	assignment := as[*ast.Assignment](t, statements(t, f)[0])
	// Keep the same source shape and spans but replace its literal value kind.
	old := as[*ast.Integer](t, assignment.Value)
	assignment.Value = &ast.Boolean{Node: ast.Node{Kind: "Boolean", Span: old.Span, Type: &ast.IntType}, Value: true}
	if diagnostics := semantic.Check(program); len(diagnostics) != 0 {
		t.Fatalf("recheck: %v", diagnostics)
	}
	requireType(t, f.Locals[0].ResolvedType, ast.BoolType)
	requireType(t, assignment.Value.GetType(), ast.BoolType)
	requireType(t, assignment.Targets[0].GetType(), ast.BoolType)
	if f.Locals[0].Type != "" {
		t.Error("recheck rewrote local source type")
	}
}
