package parser_test

import (
	"strings"
	"testing"

	"compiler/internal/parser"
)

func TestCheckParserLeavesTypesToSemanticAnalysis(t *testing.T) {
	for _, input := range []string{
		"f() returns r: int { r = true + 1; }",
		"f() returns r: int { if (1) r = g(false); else r = 0; }",
		"f(flag: bool) returns r: bool uses x: bool { x = flag; r = x and true; }",
		"f() returns r: int { assert 1; r = 0; }",
		"p() => forall(b: bool | b -> not false)",
	} {
		t.Run(input, func(t *testing.T) {
			tokens := scan(t, input)
			if _, diagnostics := parser.ParseForCheck(tokens); len(diagnostics) != 0 {
				t.Fatalf("check parser rejected expression/type syntax: %v", diagnostics)
			}
			if _, diagnostics := parser.Parse(tokens); len(diagnostics) == 0 {
				t.Fatal("HW2 parser no longer enforces its original grammar")
			}
		})
	}
}

func TestCheckParserStillRejectsInvalidSyntax(t *testing.T) {
	for _, input := range []string{
		"f(x) returns r: int { r = 1; }",
		"f() returns r { r = 1; }",
		"f() returns r: int { r = 1 }",
		"f() returns r: int { r = 1 < 2 < 3; }",
		"f() returns r: int { r = " + strings.Repeat("1 + ", 300) + "1; }",
	} {
		t.Run(input[:min(40, len(input))], func(t *testing.T) {
			_, diagnostics := parser.ParseForCheck(scan(t, input))
			requireDiagnostics(t, input, diagnostics)
		})
	}
}

func TestCheckParserRecoveryRecognizesBoolSignatures(t *testing.T) {
	input := "broken() returns r: int { r = ;\ngood(b: bool) returns result: bool { result = b; }"
	program, diagnostics := parser.ParseForCheck(scan(t, input))
	requireDiagnostics(t, input, diagnostics)
	if len(program.Declarations) != 2 {
		t.Fatalf("lost declaration during recovery: %+v", program)
	}
}
