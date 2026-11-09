package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp/syntax"
	"strings"
	"testing"

	"compiler/internal/ast"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/semantic"
	"compiler/internal/source"

	"github.com/spf13/cobra"
)

const checkSemanticInput = "f(x: int) returns r: int {\n r = missing;\n r = unknown;\n}\n"
const checkSyntaxInput = parseSyntaxInput + "later(x: int) => missing > 0\n"

func executeCheckCommand(input io.Reader, args ...string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetIn(input)
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{"check"}, args...))
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func expectedCheckJSON(t *testing.T, input string) ([]byte, []source.Diagnostic) {
	t.Helper()
	_, minimal, err := lexer.Build()
	if err != nil {
		t.Fatal(err)
	}
	result := checkResult{Diagnostics: []source.Diagnostic{}}
	tokens, err := lexer.Scan(minimal, input)
	if err != nil {
		var diagnostic *source.Diagnostic
		if !errors.As(err, &diagnostic) {
			t.Fatal(err)
		}
		result.Diagnostics = append(result.Diagnostics, *diagnostic)
	} else {
		program, diagnostics := parser.ParseForCheck(tokens)
		if program == nil {
			t.Fatal("test input must produce an AST")
		}
		result.AST = program
		result.Diagnostics = append(result.Diagnostics, diagnostics...)
		if len(diagnostics) == 0 {
			result.Diagnostics = append(result.Diagnostics, semantic.Check(program)...)
		}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n'), result.Diagnostics
}

func requireCheckEnvelope(t *testing.T, data []byte, want []byte, nullAST bool) {
	t.Helper()
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatalf("invalid JSON envelope: %v\n%s", err, data)
	}
	if len(envelope) != 2 || len(envelope["ast"]) == 0 || len(envelope["diagnostics"]) == 0 {
		t.Fatalf("expected exactly ast and diagnostics fields, got %s", data)
	}
	if (string(envelope["ast"]) == "null") != nullAST {
		t.Errorf("ast = %s, want null=%t", envelope["ast"], nullAST)
	}
	var diagnostics []source.Diagnostic
	if err := json.Unmarshal(envelope["diagnostics"], &diagnostics); err != nil {
		t.Fatal(err)
	}
	if diagnostics == nil {
		t.Error("diagnostics must be an array, not null")
	}
	if !bytes.Equal(data, want) {
		t.Errorf("check result = %s, want %s", data, want)
	}
}

func TestCheckCommand(t *testing.T) {
	want, diagnostics := expectedCheckJSON(t, parseValidInput)
	if len(diagnostics) != 0 {
		t.Fatalf("valid input produced diagnostics: %v", diagnostics)
	}
	for _, fromFile := range []bool{false, true} {
		for _, flag := range []string{"", "--out", "-o"} {
			t.Run(fmt.Sprintf("file=%t/out=%s", fromFile, flag), func(t *testing.T) {
				filename := "-"
				var input io.Reader = strings.NewReader(parseValidInput)
				if fromFile {
					filename = filepath.Join(t.TempDir(), "source.txt")
					if err := os.WriteFile(filename, []byte(parseValidInput), 0o644); err != nil {
						t.Fatal(err)
					}
					input = strings.NewReader("@")
				}
				args := []string{filename}
				outputPath := filepath.Join(t.TempDir(), "check.json")
				if flag != "" {
					args = append(args, flag, outputPath)
				}
				stdout, stderr, err := executeCheckCommand(input, args...)
				if err != nil || stderr != "" {
					t.Fatalf("stderr = %q, error = %v", stderr, err)
				}
				got := []byte(stdout)
				if flag != "" {
					if stdout != "" {
						t.Errorf("unexpected stdout with --out: %q", stdout)
					}
					got, err = os.ReadFile(outputPath)
					if err != nil {
						t.Fatal(err)
					}
					info, err := os.Stat(outputPath)
					if err != nil {
						t.Fatal(err)
					}
					if info.Mode().Perm() != 0o644 {
						t.Errorf("output permissions = %o, want 644", info.Mode().Perm())
					}
				}
				requireCheckEnvelope(t, got, want, false)
			})
		}
	}
}

func TestCheckTypedAST(t *testing.T) {
	stdout, stderr, err := executeCheckCommand(strings.NewReader(parseValidInput), "-")
	if err != nil || stderr != "" {
		t.Fatalf("stderr = %q, error = %v", stderr, err)
	}
	var result struct {
		AST struct {
			Declarations []struct {
				Parameters []ast.Variable `json:"parameters"`
				Body       struct {
					Statements []struct {
						Value struct {
							Type *ast.Type `json:"type"`
						} `json:"value"`
					} `json:"statements"`
				} `json:"body"`
			} `json:"declarations"`
		} `json:"ast"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.AST.Declarations) == 0 || len(result.AST.Declarations[0].Parameters) == 0 {
		t.Fatal("missing function and parameter in AST")
	}
	function := result.AST.Declarations[0]
	parameter := function.Parameters[0]
	if parameter.Type != "int" || parameter.ResolvedType == nil || parameter.ResolvedType.Kind != "int" {
		t.Errorf("parameter must retain its source type and have a resolved type: %+v", parameter)
	}
	if len(function.Body.Statements) == 0 {
		t.Fatal("missing assignment in AST")
	}
	typ := function.Body.Statements[0].Value.Type
	if typ == nil || typ.Kind != "int" {
		t.Errorf("assignment value type = %+v, want int", typ)
	}
}

func TestCheckDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		minimum     int
		lexical     bool
	}{
		{"semantic accumulation", checkSemanticInput, 2, false},
		{"syntax recovery skips semantics", checkSyntaxInput, 2, false},
		{"syntax at EOF", "f(x: int) returns r: int { r = ;", 1, false},
		{"lexical symbol", parseValidInput + "@", 1, true},
		{"lexical integer", parseValidInput + "01", 1, true},
		{"lexical error takes precedence", checkSyntaxInput + "@", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, diagnostics := expectedCheckJSON(t, tc.input)
			if len(diagnostics) < tc.minimum || (tc.lexical && len(diagnostics) != 1) {
				t.Fatalf("unexpected fixture diagnostics: %v", diagnostics)
			}
			if tc.input == checkSemanticInput {
				for _, line := range []int{2, 3} {
					found := false
					for _, diagnostic := range diagnostics {
						found = found || diagnostic.Span.Start.Line == line
					}
					if !found {
						t.Fatalf("missing semantic diagnostic for line %d: %v", line, diagnostics)
					}
				}
			}
			for _, fromFile := range []bool{false, true} {
				for _, toFile := range []bool{false, true} {
					t.Run(fmt.Sprintf("file=%t/out=%t", fromFile, toFile), func(t *testing.T) {
						filename, label := "-", "<stdin>"
						if fromFile {
							filename = filepath.Join(t.TempDir(), "broken.txt")
							label = filename
							if err := os.WriteFile(filename, []byte(tc.input), 0o644); err != nil {
								t.Fatal(err)
							}
						}
						args := []string{filename}
						outputPath := filepath.Join(t.TempDir(), "check.json")
						if toFile {
							if err := os.WriteFile(outputPath, []byte("replace me"), 0o644); err != nil {
								t.Fatal(err)
							}
							args = append(args, "-o", outputPath)
						}
						stdout, stderr, err := executeCheckCommand(strings.NewReader(tc.input), args...)
						if !errors.Is(err, ErrDiagnostics) {
							t.Fatalf("expected ErrDiagnostics, got %v", err)
						}
						var expectedDiagnostics strings.Builder
						for i := range diagnostics {
							fmt.Fprintf(&expectedDiagnostics, "%s:%s\n", label, &diagnostics[i])
						}
						if stderr != expectedDiagnostics.String() {
							t.Errorf("stderr = %q, want %q", stderr, expectedDiagnostics.String())
						}
						got := []byte(stdout)
						if toFile {
							if stdout != "" {
								t.Errorf("unexpected stdout with --out: %q", stdout)
							}
							got, err = os.ReadFile(outputPath)
							if err != nil {
								t.Fatal(err)
							}
						}
						requireCheckEnvelope(t, got, want, tc.lexical)
					})
				}
			}
		})
	}
}

func TestCheckInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"check"},
		{"check", "-", "extra"},
		{"check", "-", "--unknown"},
		{"check", "-", "--out"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			output, err := executeCommand(args...)
			if err == nil || output != "" {
				t.Fatalf("output = %q, error = %v; want an argument error without output", output, err)
			}
		})
	}
}

func TestCheckHelp(t *testing.T) {
	output, err := executeCommand("check", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "check <file|->") || !strings.Contains(output, "--out") {
		t.Errorf("unexpected help: %q", output)
	}
}

func TestCheckFileErrors(t *testing.T) {
	missingInput := filepath.Join(t.TempDir(), "missing.txt")
	missingOutput := filepath.Join(t.TempDir(), "missing", "check.json")
	for _, tc := range []struct {
		name, input, context string
		args                 []string
	}{
		{"input", parseValidInput, "read", []string{missingInput}},
		{"output", parseValidInput, "write check result", []string{"-", "--out", missingOutput}},
		{"empty output", parseValidInput, "write check result", []string{"-", "--out", ""}},
		{"lexical output", "@", "write check result", []string{"-", "--out", missingOutput}},
		{"syntax output", checkSyntaxInput, "write check result", []string{"-", "--out", missingOutput}},
		{"semantic output", checkSemanticInput, "write check result", []string{"-", "--out", missingOutput}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, err := executeCheckCommand(strings.NewReader(tc.input), tc.args...)
			if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), tc.context) {
				t.Fatalf("expected a wrapped file error with %q context, got %v", tc.context, err)
			}
			if errors.Is(err, ErrDiagnostics) || stdout != "" {
				t.Errorf("write/read failure must not return source diagnostics or stdout: %q, %v", stdout, err)
			}
		})
	}
}

func TestCheckReadError(t *testing.T) {
	failure := errors.New("reader failed")
	stdout, stderr, err := executeCheckCommand(parseErrorReader{failure}, "-")
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "read \"<stdin>\"") {
		t.Fatalf("expected a wrapped stdin read error, got %v", err)
	}
	if stdout != "" || stderr != "" {
		t.Errorf("unexpected output on read failure: stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestCheckWriteErrors(t *testing.T) {
	failure := errors.New("writer failed")
	for _, tc := range []struct {
		name, input string
	}{
		{"success", parseValidInput},
		{"lexical", "@"},
		{"syntax", checkSyntaxInput},
		{"semantic", checkSemanticInput},
	} {
		for _, diagnosticWriter := range []bool{false, true} {
			if diagnosticWriter && tc.input == parseValidInput {
				continue
			}
			for _, short := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stderr=%t/short=%t", tc.name, diagnosticWriter, short), func(t *testing.T) {
					writer := parseErrorWriter{failure}
					want := failure
					if short {
						writer.err = nil
						want = io.ErrShortWrite
					}
					var stdout, stderr bytes.Buffer
					cmd := NewRootCommand()
					cmd.SetIn(strings.NewReader(tc.input))
					cmd.SetOut(&stdout)
					cmd.SetErr(&stderr)
					context := "write check result"
					if diagnosticWriter {
						cmd.SetErr(writer)
						context = "write diagnostic"
					} else {
						cmd.SetOut(writer)
					}
					cmd.SetArgs([]string{"check", "-"})
					err := cmd.Execute()
					if !errors.Is(err, want) || !strings.Contains(err.Error(), context) {
						t.Fatalf("expected a wrapped %v with %q context, got %v", want, context, err)
					}
					if errors.Is(err, ErrDiagnostics) {
						t.Error("write failure must not be suppressed as source diagnostics")
					}
					if diagnosticWriter && stdout.Len() != 0 {
						t.Errorf("unexpected envelope after diagnostic write failure: %q", stdout.String())
					}
				})
			}
		}
	}
}

func TestCheckBuildError(t *testing.T) {
	originalRules := lexer.Rules
	lexer.Rules = append(lexer.Rules[:0:0], lexer.Rules...)
	lexer.Rules[0].Regex = "("
	t.Cleanup(func() { lexer.Rules = originalRules })

	stdout, stderr, err := executeCheckCommand(strings.NewReader(parseValidInput), "-")
	var regexError *syntax.Error
	if !errors.As(err, &regexError) || !strings.Contains(err.Error(), "build lexer") {
		t.Fatalf("expected a wrapped lexer build error, got %v", err)
	}
	if stdout != "" || stderr != "" {
		t.Errorf("unexpected output on build failure: stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestCheckIndependentFlags(t *testing.T) {
	first, second := NewRootCommand(), NewRootCommand()
	check, _, err := first.Find([]string{"check"})
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "first.json")
	if err := check.Flags().Set("out", outputPath); err != nil {
		t.Fatal(err)
	}
	for index, root := range []*cobra.Command{first, second} {
		for _, name := range []string{"parse", "dfa", "check"} {
			if root == first && name == "check" {
				continue
			}
			cmd, _, err := root.Find([]string{name})
			if err != nil {
				t.Fatal(err)
			}
			flag := cmd.Flags().Lookup("out")
			want := ""
			if name == "dfa" {
				want = "dfa.json"
			}
			if flag == nil {
				t.Fatalf("root %d/%s has no out flag", index, name)
			}
			if flag.Value.String() != want || flag.Changed {
				t.Errorf("root %d/%s out = %q, changed = %t", index, name, flag.Value.String(), flag.Changed)
			}
		}
	}

	var stdout, stderr bytes.Buffer
	second.SetIn(strings.NewReader(parseValidInput))
	second.SetOut(&stdout)
	second.SetErr(&stderr)
	second.SetArgs([]string{"check", "-"})
	if err := second.Execute(); err != nil || stdout.Len() == 0 || stderr.Len() != 0 {
		t.Fatalf("independent check stdout = %q, stderr = %q, error = %v", stdout.String(), stderr.String(), err)
	}
	if _, err := os.Stat(outputPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new root unexpectedly used another command's output path: %v", err)
	}
}
