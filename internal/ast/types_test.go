package ast_test

import (
	"encoding/json"
	"testing"

	"compiler/internal/ast"
)

func TestStructuralTypes(t *testing.T) {
	types := []struct {
		typ  ast.Type
		text string
	}{
		{ast.IntType, "int"},
		{ast.BoolType, "bool"},
		{ast.IntArrayType, "int[]"},
		{ast.UnknownType, "unknown"},
		{ast.ErrorType, "error"},
		{ast.Type{Kind: "tuple", Elements: []ast.Type{ast.IntType, ast.BoolType}}, "(int, bool)"},
		{ast.Type{Kind: "func", Parameters: []ast.Type{ast.IntType}, Results: []ast.Type{ast.IntType, ast.BoolType}}, "func(int) -> (int, bool)"},
		{ast.Type{Kind: "func", Results: []ast.Type{ast.BoolType}}, "func() -> (bool)"},
	}
	for i, tc := range types {
		if got := tc.typ.String(); got != tc.text {
			t.Errorf("String() = %q, want %q", got, tc.text)
		}
		data, err := json.Marshal(tc.typ)
		if err != nil {
			t.Fatal(err)
		}
		var decoded ast.Type
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		if !tc.typ.Equal(decoded) {
			t.Errorf("type lost information on JSON round trip: %s", data)
		}
		for j, other := range types {
			if got := tc.typ.Equal(other.typ); got != (i == j) {
				t.Errorf("%s Equal(%s) = %t", tc.typ, other.typ, got)
			}
		}
	}
	if (ast.Type{Kind: "array"}).Equal(ast.IntArrayType) {
		t.Error("missing element must not equal int element")
	}
	if (ast.Type{Kind: "array", Element: &ast.BoolType}).Equal(ast.IntArrayType) {
		t.Error("bool[] must not equal int[]")
	}
	if !(ast.Type{Kind: "func"}).Equal(ast.Type{Kind: "func", Parameters: []ast.Type{}, Results: []ast.Type{}}) {
		t.Error("empty and omitted signature lists must be equivalent")
	}
}
