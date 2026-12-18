package jvm

import (
	"bytes"
	"strings"
	"testing"

	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/source"
)

func compileTestProgram(t *testing.T, source string, opts Options) map[string][]byte {
	t.Helper()
	_, dfa, err := lexer.Build()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := lexer.Scan(dfa, source)
	if err != nil {
		t.Fatal(err)
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if len(diagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", diagnostics)
	}
	irProgram, diagnostics := ir.Generate(program)
	if len(diagnostics) != 0 {
		t.Fatalf("IR diagnostics: %v", diagnostics)
	}
	optimized := ir.Optimize(irProgram, ir.DefaultOptions())
	if opts.Class == "" {
		opts.Class = "Test"
	}
	files, diagnostics := Generate(optimized, opts)
	if len(diagnostics) != 0 {
		t.Fatalf("JVM diagnostics: %v", diagnostics)
	}
	return files
}

func parsedFile(t *testing.T, files map[string][]byte, name string) *testClass {
	t.Helper()
	data, ok := files[name]
	if !ok {
		names := make([]string, 0, len(files))
		for key := range files {
			names = append(names, key)
		}
		t.Fatalf("missing %s in %v", name, names)
	}
	return parseTestClass(t, data)
}

func TestDescriptorsAndABI(t *testing.T) {
	source := `
scalar(x: int) returns r: bool { r = x > 0; }
arr(a: int[]) returns r: int[] { r = a; }
pair(x: int) returns a: int, b: bool { a = x; b = x > 0; }
mixed(x: int) returns a: int, b: int[] { a = x; b[0] = x; }
`
	files := compileTestProgram(t, source, Options{Class: "Module", Entry: "scalar", Args: []string{"1"}})
	module := parsedFile(t, files, "Module.class")
	descriptors := map[string]string{}
	for _, m := range module.methods {
		descriptors[m.name] = m.desc
	}
	want := map[string]string{
		"scalar": "(I)Z",
		"arr":    "(LImmutableIntArray;)LImmutableIntArray;",
		"pair":   "(I)[I",
		"mixed":  "(I)LmixedResult;",
	}
	for name, wantDesc := range want {
		if got := descriptors[name]; got != wantDesc {
			t.Errorf("%s descriptor = %q, want %q", name, got, wantDesc)
		}
	}
	if _, ok := files["mixedResult.class"]; !ok {
		t.Fatal("POJO class mixedResult.class not generated")
	}
	if _, ok := files["pairResult.class"]; ok {
		t.Fatal("scalar tuple must use int[], not a POJO class")
	}
	pojo := parsedFile(t, files, "mixedResult.class")
	if len(pojo.fields) != 2 {
		t.Fatalf("POJO fields = %+v", pojo.fields)
	}
	if pojo.fields[0].name != "r0" || pojo.fields[0].desc != "I" ||
		pojo.fields[1].name != "r1" || pojo.fields[1].desc != "LImmutableIntArray;" {
		t.Fatalf("POJO fields = %+v", pojo.fields)
	}
	ctor := pojo.method("<init>")
	if ctor == nil || ctor.desc != "(ILImmutableIntArray;)V" {
		t.Fatalf("POJO constructor = %+v", ctor)
	}
	mainCls := parsedFile(t, files, "Main.class")
	mainMethod := mainCls.method("main")
	if mainMethod == nil || mainMethod.desc != "([Ljava/lang/String;)V" {
		t.Fatalf("Main.main = %+v", mainMethod)
	}
}

func countInvoke(t *testing.T, cls *testClass, method *testMethod, owner, name, desc string) int {
	t.Helper()
	code := method.code
	count := 0
	for pc := 0; pc+2 < len(code); pc++ {
		op := code[pc]
		if op != 0xb6 && op != 0xb7 && op != 0xb8 {
			continue
		}
		idx := uint16(code[pc+1])<<8 | uint16(code[pc+2])
		gotOwner, gotName, gotDesc := cls.cpMember(idx)
		if gotOwner == owner && gotName == name && gotDesc == desc {
			count++
		}
	}
	return count
}

func TestArrayInitializationAtEntry(t *testing.T) {
	source := `
f(a: int[]) returns r: int[] uses b: int[] { r = a; b = r; }
main() returns r: int { r = 0; }
`
	files := compileTestProgram(t, source, Options{Class: "Test", Entry: "main"})
	cls := parsedFile(t, files, "Test.class")
	m := cls.method("f")
	if m == nil {
		t.Fatal("missing method f")
	}
	got := countInvoke(t, cls, m, "ImmutableIntArray", "of", "([I)LImmutableIntArray;")
	if got != 2 {
		t.Fatalf("array initialization calls = %d, want 2 (result and local, not parameter)", got)
	}
	// The prologue must contain two new int[0] constructions before any IR code.
	if bytes.Count(m.code[:min(len(m.code), 16)], []byte{0xbc, 0x0a}) == 0 {
		t.Fatalf("prologue does not construct an empty JVM int[]: %x", m.code)
	}
}

func TestUpdateLengthBranchesAndAssertions(t *testing.T) {
	source := `
push(a: int[], x: int) returns out: int[] {
    out = a;
    out[length(out)] = x;
}
branch(n: int) returns r: int uses i {
    i = 0;
    r = 0;
    while (i < n) {
        if (i > 2) r = r + 1; else r = r + 2;
        i = i + 1;
    }
}
checked(x: int) returns r: int {
    assert x > 0;
    r = x;
}
main() returns r: int { r = 0; }
`
	files := compileTestProgram(t, source, Options{Class: "Test", Entry: "main", RuntimeAsserts: true})
	cls := parsedFile(t, files, "Test.class")

	push := cls.method("push")
	if push == nil {
		t.Fatal("missing push")
	}
	if got := countInvoke(t, cls, push, "ImmutableIntArray", "with", "(II)LImmutableIntArray;"); got != 1 {
		t.Fatalf("with calls = %d, want 1", got)
	}
	if got := countInvoke(t, cls, push, "ImmutableIntArray", "length", "()I"); got != 1 {
		t.Fatalf("length calls = %d, want 1", got)
	}

	branch := cls.method("branch")
	if branch == nil {
		t.Fatal("missing branch")
	}
	hasIfne, hasGoto, hasCompare := false, false, false
	for pc := 0; pc < len(branch.code); pc++ {
		op := branch.code[pc]
		if op == 0x9a {
			hasIfne = true
		}
		if op == 0xa7 {
			hasGoto = true
		}
		if op >= 0x9f && op <= 0xa4 {
			hasCompare = true
		}
	}
	if !hasIfne || !hasGoto || !hasCompare {
		t.Fatalf("branch code missing ifne/goto/compare: ifne=%t goto=%t compare=%t", hasIfne, hasGoto, hasCompare)
	}

	checked := cls.method("checked")
	if checked == nil {
		t.Fatal("missing checked")
	}
	if !bytes.Contains(checked.code, []byte{0xbf}) { // athrow
		t.Fatalf("checked code has no athrow with --runtime-asserts: %x", checked.code)
	}
	foundError := false
	for i := 1; i < len(cls.cp); i++ {
		if cls.cp[i].tag == 7 && cls.cpClass(uint16(i)) == "java/lang/AssertionError" {
			foundError = true
		}
	}
	if !foundError {
		t.Fatal("AssertionError class missing from constant pool")
	}
}

func TestTuplePackingAndPOJOCalls(t *testing.T) {
	source := `
pair(x: int) returns a: int, b: bool { a = x; b = x > 0; }
make() returns out: int[] { out[0] = 1; }
mixed(a: int[], x: int) returns out: int[], flag: bool {
    out = a;
    out[0] = x;
    flag = x > 0;
}
main() returns r: int uses p: int, q: bool, out: int[], flag: bool {
    p, q = pair(1);
    out, flag = mixed(make(), 2);
    if (q and flag) { r = p + out[0]; } else { r = 0; }
}
`
	files := compileTestProgram(t, source, Options{Class: "Test", Entry: "main"})
	cls := parsedFile(t, files, "Test.class")
	pair := cls.method("pair")
	if pair == nil || !bytes.Contains(pair.code, []byte{0xbc, 0x0a}) || !bytes.Contains(pair.code, []byte{0x4f}) {
		t.Fatalf("pair does not pack an int[] tuple: %+v", pair)
	}
	if pair.code[len(pair.code)-1] != 0xb0 {
		t.Fatalf("pair must return array with areturn, got %x", pair.code[len(pair.code)-1])
	}
	main := cls.method("main")
	if main == nil {
		t.Fatal("missing main")
	}
	if got := countInvoke(t, cls, main, "Test", "mixed", "(LImmutableIntArray;I)LmixedResult;"); got != 1 {
		t.Fatalf("mixed invokestatic calls = %d, want 1", got)
	}
	if !bytes.Contains(main.code, []byte{0xb4}) { // getfield unpack
		t.Fatalf("main does not unpack POJO via getfield: %x", main.code)
	}
	if got := countInvoke(t, cls, main, "Test", "pair", "(I)[I"); got != 1 {
		t.Fatalf("pair invokestatic calls = %d, want 1", got)
	}
	if !bytes.Contains(main.code, []byte{0x2e}) { // iaload unpack
		t.Fatalf("main does not unpack int[] tuple via iaload: %x", main.code)
	}
}

func TestGenerateErrorsAndEntryArguments(t *testing.T) {
	source := `main(n: int) returns r: int { r = n + 1; }`
	if _, diagnostics := compileAndGenerate(t, source, Options{Class: "Main", Entry: "main", Args: []string{"1"}}); len(diagnostics) == 0 {
		t.Fatal("class name Main must be rejected")
	}
	if _, diagnostics := compileAndGenerate(t, source, Options{Class: "Module", Entry: "missing", Args: nil}); len(diagnostics) == 0 ||
		!strings.Contains(diagnostics[0].Message, "available: main") {
		t.Fatalf("missing entry diagnostics = %v", diagnostics)
	}
	if _, diagnostics := compileAndGenerate(t, source, Options{Class: "Module", Entry: "main", Args: []string{"x"}}); len(diagnostics) == 0 {
		t.Fatal("invalid int argument must be rejected")
	}
	if _, diagnostics := compileAndGenerate(t, source, Options{Class: "Module", Entry: "main", Args: []string{"1", "2"}}); len(diagnostics) == 0 {
		t.Fatal("argument count mismatch must be rejected")
	}
	if _, diagnostics := compileAndGenerate(t, "f(a: int[]) returns r: int { r = length(a); }", Options{Class: "Module", Entry: "f"}); len(diagnostics) == 0 {
		t.Fatal("array entry parameter must be rejected")
	}
}

func compileAndGenerate(t *testing.T, source string, opts Options) (map[string][]byte, []source.Diagnostic) {
	t.Helper()
	_, dfa, err := lexer.Build()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := lexer.Scan(dfa, source)
	if err != nil {
		t.Fatal(err)
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	irProgram, diagnostics := ir.Generate(program)
	if len(diagnostics) != 0 {
		t.Fatalf("ir: %v", diagnostics)
	}
	return Generate(irProgram, opts)
}
