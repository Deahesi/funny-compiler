package semantic_test

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"compiler/internal/ast"
	"compiler/internal/automats"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/semantic"
	"compiler/internal/source"
)

var (
	lexerOnce sync.Once
	sharedDFA *automats.DFA
	lexerErr  error
)

func parse(t testing.TB, input string) *ast.Program {
	t.Helper()
	lexerOnce.Do(func() { _, sharedDFA, lexerErr = lexer.Build() })
	if lexerErr != nil {
		t.Fatalf("build lexer: %v", lexerErr)
	}
	tokens, err := lexer.Scan(sharedDFA, input)
	if err != nil {
		t.Fatalf("semantic test must be lexically valid: %v\n%s", err, input)
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if program == nil || len(diagnostics) != 0 {
		t.Fatalf("semantic test must be syntactically valid: %v\n%s", diagnostics, input)
	}
	return program
}

func check(t testing.TB, input string, want ...string) *ast.Program {
	t.Helper()
	program := parse(t, input)
	diagnostics := semantic.Check(program)
	requireMessages(t, input, diagnostics, want)
	return program
}

// Exact lists catch both missing independent errors and cascading diagnostics.
// Expectations are handwritten, never obtained by calling the checker itself.
func requireMessages(t testing.TB, input string, diagnostics []source.Diagnostic, want []string) {
	t.Helper()
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, diagnostic.Message)
		start, end := diagnostic.Span.Start.Offset, diagnostic.Span.End.Offset
		if start < 0 || end < start || end > len(input) {
			t.Errorf("diagnostic outside input: %+v", diagnostic)
			continue
		}
		if expected := spanAt(input, start, end); diagnostic.Span != expected {
			t.Errorf("diagnostic coordinates = %+v, want %+v", diagnostic.Span, expected)
		}
	}
	if len(got) != len(want) || (len(got) != 0 && !reflect.DeepEqual(got, want)) {
		t.Errorf("diagnostics:\n got: %q\nwant: %q\nsource:\n%s", got, want, input)
	}
}

func positionAt(input string, offset int) source.Position {
	position := source.Position{Offset: offset, Line: 1, Column: 1}
	for i := 0; i < offset; i++ {
		switch input[i] {
		case '\r':
			position.Line++
			position.Column = 1
		case '\n':
			if i == 0 || input[i-1] != '\r' {
				position.Line++
			}
			position.Column = 1
		default:
			position.Column++
		}
	}
	return position
}

func spanAt(input string, start, end int) source.Span {
	return source.Span{Start: positionAt(input, start), End: positionAt(input, end)}
}

func as[T any](t testing.TB, value any) T {
	t.Helper()
	result, ok := value.(T)
	if !ok {
		t.Fatalf("got %T, want %T", value, *new(T))
	}
	return result
}

func function(t testing.TB, program *ast.Program) *ast.Function {
	t.Helper()
	return as[*ast.Function](t, program.Declarations[len(program.Declarations)-1])
}

func statements(t testing.TB, f *ast.Function) []ast.Statement {
	t.Helper()
	return as[*ast.Block](t, f.Body).Statements
}

func requireType(t testing.TB, got *ast.Type, want ast.Type) {
	t.Helper()
	// Do not rely on Type.Equal: structural annotations are themselves under test.
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("type = %+v, want %+v", got, want)
	}
}

func fixture(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func unknown(name string) string {
	return fmt.Sprintf("unknown name %q (not declared before use)", name)
}

func uninitialized(name string) string {
	return fmt.Sprintf("variable %q used before initialization", name)
}

func unassigned(name string) string {
	return fmt.Sprintf("result %q is not assigned on every path", name)
}

func unresolved(name string) string {
	return fmt.Sprintf("cannot infer type of local %q: no valid assignment", name)
}

func TestDiagnosticExactTextAndSpan(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(fmt.Sprintf("newline=%q", newline), func(t *testing.T) {
			input := strings.Join([]string{"f() returns r: int {", "\tr = missing + true;", "\tr = 0;", "}"}, newline)
			program := parse(t, input)
			got := semantic.Check(program)
			missing := strings.Index(input, "missing")
			boolean := strings.Index(input, "true")
			want := []source.Diagnostic{
				{Span: spanAt(input, missing, missing+7), Message: `unknown name "missing" (not declared before use)`},
				{Span: spanAt(input, boolean, boolean+4), Message: "right operand of +: expected int, got bool"},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("diagnostics = %+v, want %+v", got, want)
			}
		})
	}
}
