package tv_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"compiler/internal/ast"
	"compiler/internal/cli"
	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/tv"
)

func requireZ3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("Z3 integration test skipped: z3 not found in PATH (install: brew install z3)")
	}
}

func TestEmitGoldenXPlusZero(t *testing.T) {
	before := &ir.Block{
		Label: "b0",
		Instructions: []ir.Instruction{{
			Op:       "binary",
			Operator: "+",
			Dests:    []string{"t"},
			Args:     []ir.Operand{ir.Ref("x"), ir.Int("0")},
		}},
	}
	after := &ir.Block{
		Label: "b0",
		Instructions: []ir.Instruction{{
			Op:    "move",
			Dests: []string{"t"},
			Args:  []ir.Operand{ir.Ref("x")},
		}},
	}
	types := map[string]ast.Type{"x": ast.IntType, "t": ast.IntType}
	got, ok := tv.Emit(before, after, types)
	if !ok {
		t.Fatal("Emit rejected the x+0 -> x fragment")
	}
	want, err := os.ReadFile(filepath.Join("testdata", "x_plus_zero.smt2"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("SMT mismatch:\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func generateProgram(t *testing.T, path string) (*ir.Program, *ir.Program) {
	t.Helper()
	input, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, dfa, err := lexer.Build()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := lexer.Scan(dfa, string(input))
	if err != nil {
		t.Fatal(err)
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if len(diagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", diagnostics)
	}
	before, diagnostics := ir.Generate(program)
	if len(diagnostics) != 0 {
		t.Fatalf("IR diagnostics: %v", diagnostics)
	}
	after := ir.Optimize(before, ir.DefaultOptions())
	return before, after
}

func findBlock(t *testing.T, p *ir.Program, function, label string) (*ir.Function, *ir.Block) {
	t.Helper()
	for _, f := range p.Functions {
		if f.Name != function {
			continue
		}
		for _, b := range f.Blocks {
			if b.Label == label {
				return f, b
			}
		}
	}
	t.Fatalf("block %s/%s not found", function, label)
	return nil, nil
}

func TestEmitRealBlockAndSkipUnsupported(t *testing.T) {
	before, after := generateProgram(t, filepath.Join("..", "..", "examples", "hw4", "arithmetic.funny"))
	bf, beforeBlock := findBlock(t, before, "compute", "b0")
	_, afterBlock := findBlock(t, after, "compute", "b0")
	smt, ok := tv.Emit(beforeBlock, afterBlock, bf.Types)
	if !ok {
		t.Fatal("Emit rejected compute/b0")
	}
	for _, want := range []string{
		"(set-logic ALL)",
		"(declare-const in_v_x Int)",
		"(assert (not (= before_t3 after_t3)))",
		"(assert (not (= before_v_r after_v_r)))",
		"(check-sat)",
		"(get-model)",
	} {
		if !strings.Contains(smt, want) {
			t.Fatalf("SMT is missing %q:\n%s", want, smt)
		}
	}

	cases := []struct {
		name string
		ins  ir.Instruction
	}{
		{"call", ir.Instruction{Op: "call", Callee: "f", Dests: []string{"t"}}},
		{"array update", ir.Instruction{Op: "update", Dests: []string{"t"}, Args: []ir.Operand{ir.Ref("a"), ir.Int("0"), ir.Int("1")}}},
		{"assert", ir.Instruction{Op: "assert", Args: []ir.Operand{ir.Bool(true)}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			block := &ir.Block{Label: "b0", Instructions: []ir.Instruction{tc.ins}}
			types := map[string]ast.Type{"t": ast.IntType, "a": ast.IntArrayType}
			if _, ok := tv.Emit(block, block, types); ok {
				t.Fatalf("Emit accepted unsupported instruction %q", tc.ins.Op)
			}
		})
	}
}

func TestTranslationValidationWithZ3(t *testing.T) {
	requireZ3(t)
	before, after := generateProgram(t, filepath.Join("..", "..", "examples", "hw4", "arithmetic.funny"))
	bf, beforeBlock := findBlock(t, before, "compute", "b0")
	_, afterBlock := findBlock(t, after, "compute", "b0")
	smt, ok := tv.Emit(beforeBlock, afterBlock, bf.Types)
	if !ok {
		t.Fatal("Emit rejected compute/b0")
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "compute_b0.smt2")
	if err := os.WriteFile(good, []byte(smt), 0o644); err != nil {
		t.Fatal(err)
	}
	status, _, err := tv.Check([]string{good})
	if err != nil {
		t.Fatal(err)
	}
	if status != "unsat" {
		t.Fatalf("valid transformation status = %q, want unsat", status)
	}

	if !tv.Corrupt(before, after) {
		t.Fatal("Corrupt did not find an x+0 -> x rule")
	}
	corrupted, ok := tv.Emit(beforeBlock, afterBlock, bf.Types)
	if !ok {
		t.Fatal("Emit rejected corrupted compute/b0")
	}
	bad := filepath.Join(dir, "compute_b0_corrupt.smt2")
	if err := os.WriteFile(bad, []byte(corrupted), 0o644); err != nil {
		t.Fatal(err)
	}
	status, model, err := tv.Check([]string{bad})
	if err != nil {
		t.Fatal(err)
	}
	if status != "sat" {
		t.Fatalf("corrupted transformation status = %q, want sat", status)
	}
	if strings.TrimSpace(model) == "" {
		t.Fatal("counterexample model is empty")
	}
}

func runCLI(stdin string, args ...string) (string, string, error) {
	cmd := cli.NewRootCommand()
	cmd.SetIn(strings.NewReader(stdin))
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestValidateCLI(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join("..", "..", "examples", "hw4", "arithmetic.funny")
	out, _, err := runCLI("", "validate", file, "-o", dir)
	if err != nil {
		t.Fatalf("validate: %v (stdout %q)", err, out)
	}
	path := filepath.Join(dir, "compute_b0.smt2")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("missing generated SMT file: %v", err)
	}
	if tv.Available() {
		if !strings.Contains(out, "compute/b0: unsat (equivalent)") {
			t.Fatalf("stdout = %q, want unsat result", out)
		}
		if out, _, err := runCLI("", "validate", file, "-o", t.TempDir(), "--corrupt"); err == nil {
			t.Fatalf("validate --corrupt unexpectedly succeeded: %q", out)
		} else if !strings.Contains(out, "sat (COUNTEREXAMPLE:") {
			t.Fatalf("stdout = %q, want counterexample output", out)
		}
	} else {
		for _, want := range []string{"compute/b0: wrote", "z3 not found", ".smt2"} {
			if !strings.Contains(out, want) {
				t.Fatalf("stdout = %q, want %q", out, want)
			}
		}
	}
}
