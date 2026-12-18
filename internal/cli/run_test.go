package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
)

var (
	testRuntimeJar string
	jvmSkipReason  string
)

func TestMain(m *testing.M) {
	jvmSkipReason = prepareJVM()
	os.Exit(m.Run())
}

func prepareJVM() string {
	for _, tool := range []string{"java", "javac", "jar"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Sprintf("%s not found in PATH", tool)
		}
	}
	for _, tool := range []string{"java", "javac"} {
		if out, err := exec.Command(tool, "-version").CombinedOutput(); err != nil {
			return fmt.Sprintf("%s unavailable: %v (%s)", tool, err, strings.TrimSpace(string(out)))
		}
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return err.Error()
	}
	build := exec.Command("sh", "runtime/build.sh")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Sprintf("build funny-runtime.jar: %v: %s", err, strings.TrimSpace(string(out)))
	}
	jar := filepath.Join(root, "runtime", "funny-runtime.jar")
	if _, err := os.Stat(jar); err != nil {
		return err.Error()
	}
	testRuntimeJar = jar
	return ""
}

func requireJVM(t *testing.T) {
	t.Helper()
	if jvmSkipReason != "" {
		t.Skip("JVM integration test skipped: " + jvmSkipReason)
	}
}

func executeCLI(stdin string, args ...string) (string, string, error) {
	cmd := NewRootCommand()
	cmd.SetIn(strings.NewReader(stdin))
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

func runJava(t *testing.T, classDir, mainClass string, javaArgs ...string) (string, string, int) {
	t.Helper()
	requireJVM(t)
	args := []string{"-cp", classDir + string(os.PathListSeparator) + testRuntimeJar, mainClass}
	args = append(args, javaArgs...)
	cmd := exec.Command("java", args...)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	if err == nil {
		return out.String(), errOut.String(), 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run java: %v", err)
	}
	return out.String(), errOut.String(), exitErr.ExitCode()
}

func examplePath(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

func TestPositiveExamplesOnJVM(t *testing.T) {
	requireJVM(t)
	files, err := filepath.Glob(examplePath("examples", "fin", "*.funny"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no positive examples found")
	}
	for _, file := range files {
		name := filepath.Base(file)
		t.Run(name, func(t *testing.T) {
			expectedBytes, err := os.ReadFile(strings.TrimSuffix(file, ".funny") + ".expected")
			if err != nil {
				t.Fatal(err)
			}
			expected := string(expectedBytes)
			dir := t.TempDir()
			stdout, stderr, err := executeCLI("", "compile", file, "-o", dir)
			if err != nil || stdout != "" || stderr != "" {
				t.Fatalf("compile: stdout=%q stderr=%q err=%v", stdout, stderr, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "Main.class")); err != nil {
				t.Fatalf("Main.class not written: %v", err)
			}
			out, errOut, code := runJava(t, dir, "Main")
			if code != 0 || out != expected {
				t.Fatalf("java: code=%d stdout=%q stderr=%q, want %q", code, out, errOut, expected)
			}
			// Optimizations disabled must produce the same observable output.
			runOut, runErr, err := executeCLI("", "run", file, "--opt=false", "--classpath", testRuntimeJar)
			if err != nil {
				t.Fatalf("run --opt=false: %v (stderr %q)", err, runErr)
			}
			if runOut != expected || runErr != "" {
				t.Fatalf("run --opt=false: stdout=%q stderr=%q, want %q", runOut, runErr, expected)
			}
		})
	}
}

func TestGrowArrayExample(t *testing.T) {
	requireJVM(t)
	file := examplePath("examples", "step07", "growarray.funny")
	expectedBytes, err := os.ReadFile(examplePath("examples", "step07", "growarray.expected"))
	if err != nil {
		t.Fatal(err)
	}
	expected := string(expectedBytes)
	dir := t.TempDir()
	_, stderr, err := executeCLI("", "compile", file, "-o", dir, "--entry", "grow")
	if err != nil || stderr != "" {
		t.Fatalf("compile: stderr=%q err=%v", stderr, err)
	}
	for _, name := range []string{"growarray.class", "growResult.class", "Main.class"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("missing generated %s: %v", name, err)
		}
	}
	out, errOut, code := runJava(t, dir, "Main")
	if code != 0 || out != expected {
		t.Fatalf("java: code=%d stdout=%q stderr=%q, want %q", code, out, errOut, expected)
	}
	runOut, runErr, err := executeCLI("", "run", file, "--entry", "grow", "--classpath", testRuntimeJar)
	if err != nil {
		t.Fatalf("run: %v (stderr %q)", err, runErr)
	}
	if runOut != expected || runErr != "" {
		t.Fatalf("run: stdout=%q stderr=%q, want %q", runOut, runErr, expected)
	}
}

func TestRuntimeExceptionsOnJVM(t *testing.T) {
	requireJVM(t)
	cases := []struct {
		name, source, exception, frame string
	}{
		{"division by zero", "main() returns r: int { r = 1 / 0; }", "ArithmeticException", ""},
		{"read out of bounds", "main() returns r: int uses a: int[] { r = a[0]; }", "ArrayIndexOutOfBoundsException", ""},
		{"negative write", "main() returns a: int[] { a[-1] = 5; }", "ArrayIndexOutOfBoundsException", "ImmutableIntArray.with"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, err := executeCLI(tc.source, "run", "-", "--classpath", testRuntimeJar)
			var exitErr *ExitError
			if !errors.As(err, &exitErr) || exitErr.Code == 0 {
				t.Fatalf("expected non-zero ExitError, got %v (stderr %q)", err, stderr)
			}
			if !strings.Contains(stderr, tc.exception) {
				t.Fatalf("stderr = %q, want %s", stderr, tc.exception)
			}
			if tc.frame != "" && !strings.Contains(stderr, tc.frame) {
				t.Fatalf("stderr = %q, want frame %s", stderr, tc.frame)
			}
		})
	}
}

func TestRuntimeAssertsFlag(t *testing.T) {
	requireJVM(t)
	cases := []struct {
		name, source string
	}{
		{"assert", "main() returns r: int { assert 1 == 2; r = 7; }"},
		{"assume", "main() returns r: int { assume false; r = 7; }"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/enabled", func(t *testing.T) {
			out, stderr, err := executeCLI(tc.source, "run", "-", "--runtime-asserts", "--classpath", testRuntimeJar)
			var exitErr *ExitError
			if !errors.As(err, &exitErr) || exitErr.Code == 0 {
				t.Fatalf("expected non-zero ExitError, got %v", err)
			}
			if out != "" {
				t.Fatalf("stdout = %q, want empty", out)
			}
			if !strings.Contains(stderr, "AssertionError") {
				t.Fatalf("stderr = %q, want AssertionError", stderr)
			}
		})
		t.Run(tc.name+"/disabled", func(t *testing.T) {
			out, stderr, err := executeCLI(tc.source, "run", "-", "--classpath", testRuntimeJar)
			if err != nil {
				t.Fatalf("run: %v (stderr %q)", err, stderr)
			}
			if out != "7\n" || stderr != "" {
				t.Fatalf("stdout = %q, stderr = %q, want 7 and empty stderr", out, stderr)
			}
		})
	}
}

func TestNegativeExamples(t *testing.T) {
	files, err := filepath.Glob(examplePath("examples", "fin", "negative", "*.funny"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no negative examples found")
	}
	location := regexp.MustCompile(`:[1-9][0-9]*:[1-9][0-9]*: `)
	for _, file := range files {
		name := filepath.Base(file)
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			stdout, stderr, err := executeCLI("", "compile", file, "-o", dir)
			if !errors.Is(err, ErrDiagnostics) {
				t.Fatalf("expected ErrDiagnostics, got %v (stderr %q)", err, stderr)
			}
			if stdout != "" {
				t.Fatalf("unexpected stdout %q", stdout)
			}
			if !location.MatchString(stderr) {
				t.Fatalf("diagnostic without position: %q", stderr)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("negative compile wrote files: %v", entries)
			}
		})
	}
	// run also stops at diagnostics before invoking the JVM.
	t.Run("run", func(t *testing.T) {
		file := files[0]
		stdout, stderr, err := executeCLI("", "run", file, "--classpath", testRuntimeJar)
		if !errors.Is(err, ErrDiagnostics) || stdout != "" || !location.MatchString(stderr) {
			t.Fatalf("run negative: stdout=%q stderr=%q err=%v", stdout, stderr, err)
		}
	})
}

func TestCompileOutputsAndDefaultClassNames(t *testing.T) {
	source := "main() returns r: int { r = 1; }\n"
	file := filepath.Join(t.TempDir(), "my-file.funny")
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stdout, stderr, err := executeCLI("", "compile", file, "-o", dir)
	if err != nil || stdout != "" || stderr != "" {
		t.Fatalf("compile: stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	for _, name := range []string{"my_file.class", "Main.class"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	stdinDir := t.TempDir()
	if _, stderr, err := executeCLI(source, "compile", "-", "-o", stdinDir); err != nil || stderr != "" {
		t.Fatalf("stdin compile: stderr=%q err=%v", stderr, err)
	}
	for _, name := range []string{"Module.class", "Main.class"} {
		if _, err := os.Stat(filepath.Join(stdinDir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
}

func TestEntryArgumentsAndClassFlags(t *testing.T) {
	requireJVM(t)
	source := "main(n: int, flag: bool) returns r: int {\n    if (flag) r = n * 2; else r = n;\n}\n"
	dir := t.TempDir()
	_, stderr, err := executeCLI(source, "compile", "-", "-o", dir, "--class", "ArgsMod", "--args", "5, true")
	if err != nil || stderr != "" {
		t.Fatalf("compile: stderr=%q err=%v", stderr, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ArgsMod.class")); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runJava(t, dir, "Main")
	if code != 0 || out != "10\n" {
		t.Fatalf("embedded args: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	out, errOut, code = runJava(t, dir, "Main", "7", "false")
	if code != 0 || out != "7\n" {
		t.Fatalf("runtime args: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	out, errOut, code = runJava(t, dir, "Main", "7")
	if code != 2 || !strings.Contains(errOut, "expects 2 argument") || strings.Contains(errOut, "ArrayIndexOutOfBoundsException") {
		t.Fatalf("incomplete runtime args: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	runOut, runErr, err := executeCLI(source, "run", "-", "--class", "ArgsMod", "--args", "3,false", "--classpath", testRuntimeJar)
	if err != nil || runOut != "3\n" || runErr != "" {
		t.Fatalf("run args: stdout=%q stderr=%q err=%v", runOut, runErr, err)
	}
	_, stderr, err = executeCLI(source, "compile", "-", "-o", t.TempDir(), "--args", "1,x")
	if !errors.Is(err, ErrDiagnostics) || !strings.Contains(stderr, "expected bool") {
		t.Fatalf("invalid args: stderr=%q err=%v", stderr, err)
	}
}

func TestCompileDiagnosticOptions(t *testing.T) {
	for _, tc := range []struct {
		name, source, flag, value, want string
	}{
		{"bad class", "main() returns r: int { r = 1; }", "--class", "Main", "conflicts"},
		{"missing entry", "main() returns r: int { r = 1; }", "--entry", "nope", "available: main"},
		{"arg count", "main(n: int) returns r: int { r = n; }", "--args", "1,2", "expects 1 argument"},
		{"array entry", "f(a: int[]) returns r: int { r = length(a); }", "--entry", "f", "arrays are not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"compile", "-", "-o", t.TempDir(), tc.flag, tc.value}
			if tc.name == "array entry" {
				args = []string{"compile", "-", "-o", t.TempDir(), "--entry", "f"}
			}
			stdout, stderr, err := executeCLI(tc.source, args...)
			if !errors.Is(err, ErrDiagnostics) || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
			}
		})
	}
}

func formatIRValues(values []ir.Value) string {
	var b strings.Builder
	for _, v := range values {
		switch v.Kind {
		case "int":
			b.WriteString(v.Integer)
		case "bool":
			if v.Boolean {
				b.WriteString("true")
			} else {
				b.WriteString("false")
			}
		case "array":
			b.WriteString("[" + strings.Join(v.Array, ", ") + "]")
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestJVMOutputMatchesReferenceInterpreter(t *testing.T) {
	requireJVM(t)
	cases := []struct {
		name, source, fn string
		args             []ir.Value
	}{
		{"arithmetic", "compute(x: int) returns r: int { r = (x + 2) * 3 - 1; }", "compute", []ir.Value{ir.Integer(5)}},
		{"branch", "sign(x: int) returns r: int { if (x < 0) r = -1; else { if (x == 0) r = 0; else r = 1; } }", "sign", []ir.Value{ir.Integer(-3)}},
		{"loop", "sum(n: int) returns r: int uses i { i = 0; r = 0; while (i < n) { r = r + i; i = i + 1; } }", "sum", []ir.Value{ir.Integer(5)}},
		{"bool", "positive(x: int) returns r: bool { r = x > 0; }", "positive", []ir.Value{ir.Integer(7)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, dfa, err := lexer.Build()
			if err != nil {
				t.Fatal(err)
			}
			tokens, err := lexer.Scan(dfa, tc.source)
			if err != nil {
				t.Fatal(err)
			}
			program, diagnostics := parser.ParseForCheck(tokens)
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			irProgram, diagnostics := ir.Generate(program)
			if len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			optimized := ir.Optimize(irProgram, ir.DefaultOptions())
			wantValues, err := ir.Execute(optimized, tc.fn, tc.args, 100000)
			if err != nil {
				t.Fatal(err)
			}
			argParts := make([]string, len(tc.args))
			for i, v := range tc.args {
				argParts[i] = v.Integer
			}
			out, stderr, err := executeCLI(tc.source, "run", "-", "--entry", tc.fn, "--args", strings.Join(argParts, ","), "--classpath", testRuntimeJar)
			if err != nil {
				t.Fatalf("run: %v (stderr %q)", err, stderr)
			}
			if expected := formatIRValues(wantValues); out != expected {
				t.Fatalf("JVM stdout = %q, IR interpreter = %q", out, expected)
			}
		})
	}
}
