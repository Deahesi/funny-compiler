package ir_test

import (
	"compiler/internal/ast"
	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var scanOnce sync.Once
var scanSource func(string) ([]lexer.Token, error)

func generate(t *testing.T, text string) *ir.Program {
	t.Helper()
	scanOnce.Do(func() {
		_, dfa, err := lexer.Build()
		if err != nil {
			t.Fatal(err)
		}
		scanSource = func(s string) ([]lexer.Token, error) { return lexer.Scan(dfa, s) }
	})
	tokens, err := scanSource(text)
	if err != nil {
		t.Fatal(err)
	}
	p, ds := parser.ParseForCheck(tokens)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	result, ds := ir.Generate(p)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	validate(t, result)
	return result
}

func validate(t *testing.T, p *ir.Program) {
	t.Helper()
	for _, f := range p.Functions {
		labels := map[string]bool{}
		for _, b := range f.Blocks {
			if labels[b.Label] {
				t.Fatal("duplicate block")
			}
			labels[b.Label] = true
		}
		for _, b := range f.Blocks {
			for _, target := range b.Terminator.Targets {
				if !labels[target] {
					t.Fatal("dangling edge")
				}
			}
			want := 0
			switch b.Terminator.Op {
			case "branch":
				want = 2
			case "jump":
				want = 1
			case "return":
			default:
				t.Fatal("unterminated block")
			}
			if len(b.Terminator.Targets) != want {
				t.Fatal("terminator arity")
			}
			for _, i := range b.Instructions {
				for _, d := range i.Dests {
					if _, ok := f.Types[d]; !ok {
						t.Fatal("missing destination type")
					}
				}
				for _, a := range i.Args {
					if a.Kind == "ref" {
						if _, ok := f.Types[a.Value]; !ok {
							t.Fatal("missing operand type")
						}
					}
				}
			}
		}
		allocation := ir.Allocate(f)
		for v, neighbors := range allocation.Edges {
			for _, n := range neighbors {
				if v == n || allocation.Colors[v] == allocation.Colors[n] {
					t.Fatalf("invalid coloring: %s %s", v, n)
				}
				found := false
				for _, back := range allocation.Edges[n] {
					found = found || back == v
				}
				if !found {
					t.Fatal("asymmetric graph")
				}
			}
		}
		if !reflect.DeepEqual(allocation, ir.Allocate(f)) {
			t.Fatal("nondeterministic coloring")
		}
	}
}

func equivalence(t *testing.T, p *ir.Program, fn string, args, want []ir.Value) {
	t.Helper()
	for mask := 0; mask < 8; mask++ {
		options := ir.Options{Constants: mask&1 != 0, Algebra: mask&2 != 0, DCE: mask&4 != 0}
		after := ir.Optimize(p, options)
		validate(t, after)
		got, err := ir.Execute(after, fn, args, 100000)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("options %+v: got %+v, %v; want %+v", options, got, err, want)
		}
	}
}

func TestExecutionAndOptimization(t *testing.T) {
	for _, tc := range []struct {
		name, source, fn string
		args, want       []ir.Value
	}{
		{"arithmetic", "f(x: int) returns r: int uses a,dead { a = 2 + 3 * 4; dead = a + 1; r = (x + 0) * 1 + a; }", "f", []ir.Value{ir.Integer(9)}, []ir.Value{ir.Integer(23)}},
		{"branch true", "f(b: bool) returns r: int uses x { if (b) x = 1; else x = 2; r = x + 3; }", "f", []ir.Value{ir.Boolean(true)}, []ir.Value{ir.Integer(4)}},
		{"branch false", "f(b: bool) returns r: int uses x { if (b) x = 1; else x = 2; r = x + 3; }", "f", []ir.Value{ir.Boolean(false)}, []ir.Value{ir.Integer(5)}},
		{"loop", "f(n: int) returns r: int uses i { i = 0; r = 0; while (i < n) { r = r + i; i = i + 1; } }", "f", []ir.Value{ir.Integer(10)}, []ir.Value{ir.Integer(45)}},
		{"zero iterations", "f(n: int) returns r: int uses i { i = 0; r = 0; while (i < n) { r = r + i; i = i + 1; } }", "f", []ir.Value{ir.Integer(0)}, []ir.Value{ir.Integer(0)}},
		{"recursion", "fact(n: int) returns r: int { if (n <= 1) r = 1; else r = n * fact(n - 1); }", "fact", []ir.Value{ir.Integer(6)}, []ir.Value{ir.Integer(720)}},
		{"multiple returns", "pair(x: int) returns a: int,b: bool { a = x + 1; b = x > 0; } f() returns r: int uses x,y { x,y = pair(2); if (y) r = x; else r = 0; }", "f", nil, []ir.Value{ir.Integer(3)}},
		{"functional array", "f(a: int[]) returns r: int,out: int[] uses b { b = a; b[0] = 9; r = a[0]; out = b; }", "f", []ir.Value{ir.Array(1, 2)}, []ir.Value{ir.Integer(1), ir.Array(9, 2)}},
		{"reassignment kills constants", "f() returns r: int uses x { x = 1; x = x + 2; r = x; }", "f", nil, []ir.Value{ir.Integer(3)}},
		{"formula", "positive(x: int) => x > 0 f(x: int) returns r: bool { r = positive(x); assert r; assume r; }", "f", []ir.Value{ir.Integer(4)}, []ir.Value{ir.Boolean(true)}},
		{"negative division", "f() returns r: int { r = -7 / 3; }", "f", nil, []ir.Value{ir.Integer(-2)}},
		{"max int32", "f() returns r: int { r = 2147483647; }", "f", nil, []ir.Value{ir.Integer(2147483647)}},
		{"min int32", "f() returns r: int { r = -2147483648; }", "f", nil, []ir.Value{ir.Integer(-2147483648)}},
		{"array length", "total(a: int[]) returns r: int uses i { i = 0; r = 0; while (i < length(a)) { r = r + a[i]; i = i + 1; } }", "total", []ir.Value{ir.Array(1, 2, 3)}, []ir.Value{ir.Integer(6)}},
		{"array extension", "push(a: int[], x: int) returns out: int[] { out = a; out[length(a)] = x; }", "push", []ir.Value{ir.Array(1), ir.Integer(9)}, []ir.Value{ir.Array(1, 9)}},
	} {
		t.Run(tc.name, func(t *testing.T) { equivalence(t, generate(t, tc.source), tc.fn, tc.args, tc.want) })
	}
}

func TestArithmeticInputs(t *testing.T) {
	p := generate(t, "f(x: int,y: int) returns r: int uses a,b,dead { a = x * 1 + 0; b = y - 0; dead = x * 0; r = (a + b) * (x - y); }")
	for x := int64(-6); x <= 6; x++ {
		for y := int64(-6); y <= 6; y++ {
			equivalence(t, p, "f", []ir.Value{ir.Integer(x), ir.Integer(y)}, []ir.Value{ir.Integer((x + y) * (x - y))})
		}
	}
}

func TestShortCircuit(t *testing.T) {
	for _, tc := range []struct {
		expression string
		want       bool
	}{
		{"false and (1 / 0 > 0)", false}, {"true or (1 / 0 > 0)", true}, {"false -> (1 / 0 > 0)", true},
		{"true and (false or true)", true}, {"true -> false", false}, {"false or false", false},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			equivalence(t, generate(t, "f() returns r: bool { r = "+tc.expression+"; }"), "f", nil, []ir.Value{ir.Boolean(tc.want)})
		})
	}
}

func TestObservableFailuresArePreserved(t *testing.T) {
	for _, tc := range []struct {
		source, message string
		args            []ir.Value
	}{
		{"f() returns r: int uses dead { dead = 1 / 0; r = 1; }", "division by zero", nil},
		{"f(x: int) returns r: int uses dead { dead = 1 / x; r = 1; }", "division by zero", []ir.Value{ir.Integer(0)}},
		{"f(a: int[]) returns r: int uses dead { dead = a[2]; r = 1; }", "array index out of bounds", []ir.Value{ir.Array(1)}},
		{"f(a: int[]) returns r: int uses dead: int[] { dead = a; dead[2] = 1; r = 1; }", "array index out of bounds", []ir.Value{ir.Array(1)}},
		{"f(a: int[]) returns out: int[] { out = a; out[2] = 9; }", "array index out of bounds", []ir.Value{ir.Array(1)}},
		{"f(a: int[]) returns r: int { r = a[length(a)]; }", "array index out of bounds", []ir.Value{ir.Array(1)}},
		{"f() returns r: int { r = 2147483647 + 1; }", "integer overflow", nil},
		{"f(x: int) returns r: int { r = x + 1; }", "integer overflow", []ir.Value{ir.Integer(2147483647)}},
		{"f() returns r: int { r = -(-2147483648); }", "integer overflow", nil},
		{"f() returns r: int { r = -2147483648 / -1; }", "integer overflow", nil},
		{"bad() returns r: int { r = 1 / 0; } f() returns r: int uses dead { dead = bad(); r = 1; }", "division by zero", nil},
		{"f() returns r: int { assert false; r = 1; }", "assert failed", nil},
		{"f() returns r: int { assume false; r = 1; }", "assume failed", nil},
	} {
		p := generate(t, tc.source)
		for _, q := range []*ir.Program{p, ir.Optimize(p, ir.DefaultOptions())} {
			_, err := ir.Execute(q, "f", tc.args, 1000)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("got %v, want %s", err, tc.message)
			}
		}
	}
}

func hasInstruction(p *ir.Program, op, operator string) bool {
	for _, f := range p.Functions {
		for _, b := range f.Blocks {
			for _, i := range b.Instructions {
				if i.Op == op && (operator == "" || i.Operator == operator) {
					return true
				}
			}
		}
	}
	return false
}

func TestIntegerLiteralRangeDiagnostics(t *testing.T) {
	for _, literal := range []string{"999999999999999999999999999999", "2147483648", "-2147483649"} {
		t.Run(literal, func(t *testing.T) {
			text := "f() returns r: int { r = " + literal + "; }"
			tokens, err := scanSourceForTest(t, text)
			if err != nil {
				t.Fatal(err)
			}
			p, ds := parser.ParseForCheck(tokens)
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			out, ds := ir.Generate(p)
			if out != nil || len(ds) != 1 || ds[0].Span.Start.Line == 0 || ds[0].Span.Start.Column == 0 {
				t.Fatalf("got %v, %+v", out, ds)
			}
			if !strings.Contains(ds[0].Message, "out of int32 range") || !strings.Contains(ds[0].Message, literal) {
				t.Fatalf("unexpected diagnostic %q", ds[0].Message)
			}
		})
	}
}

func TestOverflowStaysObservable(t *testing.T) {
	for _, tc := range []struct{ name, source, op, operator string }{
		{"add", "f() returns r: int { r = 2147483647 + 1; }", "binary", "+"},
		{"negate", "f() returns r: int { r = -(-2147483648); }", "unary", "-"},
		{"divide", "f() returns r: int { r = -2147483648 / -1; }", "binary", "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := generate(t, tc.source)
			after := ir.Optimize(p, ir.DefaultOptions())
			validate(t, after)
			if !hasInstruction(after, tc.op, tc.operator) {
				t.Fatal("overflowing operation was folded away")
			}
			for _, q := range []*ir.Program{p, after} {
				if _, err := ir.Execute(q, "f", nil, 1000); err == nil || !strings.Contains(err.Error(), "integer overflow") {
					t.Fatalf("got %v, want integer overflow", err)
				}
			}
		})
	}
}

func TestDCEObservableRule(t *testing.T) {
	t.Run("dead length removed", func(t *testing.T) {
		p := generate(t, "f(a: int[]) returns r: int uses dead { dead = length(a); r = 1; }")
		if !hasInstruction(p, "length", "") {
			t.Fatal("missing length instruction")
		}
		after := ir.Optimize(p, ir.DefaultOptions())
		validate(t, after)
		if hasInstruction(after, "length", "") {
			t.Fatal("dead length was not removed")
		}
	})
	t.Run("dead ref arithmetic preserved", func(t *testing.T) {
		p := generate(t, "f(x: int, y: int) returns r: int uses dead { dead = x + y; r = 1; }")
		after := ir.Optimize(p, ir.DefaultOptions())
		validate(t, after)
		if !hasInstruction(after, "binary", "+") {
			t.Fatal("potentially overflowing arithmetic was removed")
		}
	})
	t.Run("dead constant arithmetic removed", func(t *testing.T) {
		p := generate(t, "f() returns r: int uses dead { dead = 14 + 100; r = 1; }")
		if !hasInstruction(p, "binary", "+") {
			t.Fatal("missing arithmetic instruction")
		}
		after := ir.Optimize(p, ir.DefaultOptions())
		validate(t, after)
		if hasInstruction(after, "binary", "+") {
			t.Fatal("dead constant arithmetic was not removed")
		}
	})
	t.Run("dead comparison removed", func(t *testing.T) {
		p := generate(t, "f(x: int, y: int) returns r: int uses dead { dead = x > y; r = 1; }")
		if !hasInstruction(p, "binary", ">") {
			t.Fatal("missing comparison instruction")
		}
		after := ir.Optimize(p, ir.DefaultOptions())
		validate(t, after)
		if hasInstruction(after, "binary", ">") {
			t.Fatal("dead comparison was not removed")
		}
	})
}

func TestArrayExtensionValueSemantics(t *testing.T) {
	p := generate(t, "push(a: int[], x: int) returns out: int[] { out = a; out[length(a)] = x; }")
	input := ir.Array(1)
	for mask := 0; mask < 8; mask++ {
		options := ir.Options{Constants: mask&1 != 0, Algebra: mask&2 != 0, DCE: mask&4 != 0}
		after := ir.Optimize(p, options)
		got, err := ir.Execute(after, "push", []ir.Value{input, ir.Integer(9)}, 10000)
		if err != nil || !reflect.DeepEqual(got, []ir.Value{ir.Array(1, 9)}) {
			t.Fatalf("options %+v: got %+v, %v", options, got, err)
		}
		if !reflect.DeepEqual(input, ir.Array(1)) {
			t.Fatalf("input array mutated: %+v", input)
		}
	}
}

func TestLengthLiveness(t *testing.T) {
	f := &ir.Function{Name: "f", Types: map[string]ast.Type{"v:a": ast.IntArrayType, "t0": ast.IntType}, Blocks: []*ir.Block{
		{Label: "entry", Instructions: []ir.Instruction{{Op: "length", Dests: []string{"t0"}, Args: []ir.Operand{ir.Ref("v:a")}}}, Terminator: ir.Terminator{Op: "return", Args: []ir.Operand{ir.Ref("t0")}}},
	}}
	live := ir.Live(f)
	if !reflect.DeepEqual(live.In["entry"], []string{"v:a"}) {
		t.Fatalf("unexpected liveness %+v", live)
	}
}

func TestLivenessAtLoopFixedPoint(t *testing.T) {
	f := &ir.Function{Name: "loop", Types: map[string]ast.Type{"v:x": ast.IntType}, Blocks: []*ir.Block{
		{Label: "entry", Instructions: []ir.Instruction{{Op: "move", Dests: []string{"v:x"}, Args: []ir.Operand{ir.Int("0")}}}, Terminator: ir.Terminator{Op: "jump", Targets: []string{"loop"}}},
		{Label: "loop", Instructions: []ir.Instruction{{Op: "binary", Operator: "+", Dests: []string{"v:x"}, Args: []ir.Operand{ir.Ref("v:x"), ir.Int("1")}}}, Terminator: ir.Terminator{Op: "branch", Args: []ir.Operand{ir.Bool(true)}, Targets: []string{"loop", "exit"}}},
		{Label: "exit", Terminator: ir.Terminator{Op: "return", Args: []ir.Operand{ir.Ref("v:x")}}},
	}}
	live := ir.Live(f)
	if len(live.In["entry"]) != 0 || !reflect.DeepEqual(live.Out["entry"], []string{"v:x"}) || !reflect.DeepEqual(live.In["loop"], []string{"v:x"}) || !reflect.DeepEqual(live.Out["loop"], []string{"v:x"}) {
		t.Fatalf("unexpected liveness %+v", live)
	}
	cfg := ir.BuildCFG(f)
	if !reflect.DeepEqual(cfg.Successors["loop"], []string{"loop", "exit"}) || !reflect.DeepEqual(cfg.Predecessors["loop"], []string{"entry", "loop"}) {
		t.Fatalf("bad CFG %+v", cfg)
	}
}

func TestOptimizationFlagsAndMetrics(t *testing.T) {
	p := generate(t, "f(x: int) returns r: int uses dead { dead = 9 + 8; r = x + 0; }")
	before, _ := json.Marshal(p)
	disabled := ir.Optimize(p, ir.Options{})
	data, _ := json.Marshal(disabled)
	if string(before) != string(data) {
		t.Fatal("disabled optimization changed IR")
	}
	after := ir.Optimize(p, ir.DefaultOptions())
	a, b := ir.Analyze(p)[0].Metrics, ir.Analyze(after)[0].Metrics
	if b.Instructions >= a.Instructions || b.Temporaries >= a.Temporaries {
		t.Fatalf("no reduction: %+v -> %+v", a, b)
	}
	unchanged, _ := json.Marshal(p)
	if string(before) != string(unchanged) {
		t.Fatal("optimizer mutated input")
	}
	for _, options := range []ir.Options{{Constants: true}, {Algebra: true}, {DCE: true}} {
		q := ir.Optimize(p, options)
		data, _ := json.Marshal(q)
		if string(data) == string(before) {
			t.Fatalf("pass has no effect %+v", options)
		}
	}
}

func TestInterferenceHasExpectedEdges(t *testing.T) {
	p := generate(t, "f(a: int,b: int,c: int) returns r: int uses x { x = a + b; r = x * c; }")
	g := ir.Allocate(p.Functions[0])
	for _, pair := range [][2]string{{"v:a", "v:b"}, {"v:a", "v:c"}, {"v:b", "v:c"}, {"t0", "v:c"}} {
		found := false
		for _, n := range g.Edges[pair[0]] {
			found = found || n == pair[1]
		}
		if !found {
			t.Fatalf("missing conflict %v: %+v", pair, g.Edges)
		}
	}
	if g.ColorCount < 3 {
		t.Fatal("three live parameters require three colors")
	}
}

func TestRejectInvalidASTAndExecutableQuantifiers(t *testing.T) {
	if p, ds := ir.Generate(nil); p != nil || len(ds) == 0 {
		t.Fatal("nil AST accepted")
	}
	for _, source := range []string{"f() returns r: int { r = missing; }", "p() => forall(i: int | i >= 0)"} {
		tokens, err := scanSourceForTest(t, source)
		if err != nil {
			t.Fatal(err)
		}
		p, ds := parser.ParseForCheck(tokens)
		if len(ds) > 0 {
			t.Fatal(ds)
		}
		q, ds := ir.Generate(p)
		if q != nil || len(ds) == 0 || ds[0].Span.Start.Line == 0 {
			t.Fatal("invalid input not diagnosed", ds)
		}
	}
	generate(t, "f(x: int) requires forall(i: int | i == i) returns r: int ensures r == x { r = x; }")
}

func scanSourceForTest(t *testing.T, s string) ([]lexer.Token, error) {
	t.Helper()
	_, dfa, err := lexer.Build()
	if err != nil {
		return nil, err
	}
	return lexer.Scan(dfa, s)
}

func TestInterpreterLimits(t *testing.T) {
	p := generate(t, "f() returns r: int { r = 0; while (true) r = r + 1; }")
	if _, err := ir.Execute(p, "f", nil, 50); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatal("infinite loop not bounded", err)
	}
	p = generate(t, "f() returns r: int { r = f(); }")
	if _, err := ir.Execute(p, "f", nil, 10000); err == nil || !strings.Contains(err.Error(), "call depth") {
		t.Fatal("recursion not bounded", err)
	}
}
