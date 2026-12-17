package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestIRCommand(t *testing.T) {
	for _, file := range []bool{false, true} {
		for _, flag := range []string{"", "-o", "--out"} {
			cmd := NewRootCommand()
			var stdout, stderr strings.Builder
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetIn(strings.NewReader("f() returns r: int { r = 2 + 3; }"))
			input := "-"
			if file {
				input = filepath.Join(t.TempDir(), "input.funny")
				if err := os.WriteFile(input, []byte("f() returns r: int { r = 2 + 3; }"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"ir", input}
			output := filepath.Join(t.TempDir(), "ir.json")
			if flag != "" {
				args = append(args, flag, output)
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			data := []byte(stdout.String())
			if flag != "" {
				if stdout.Len() != 0 {
					t.Fatal("unexpected stdout")
				}
				var err error
				data, err = os.ReadFile(output)
				if err != nil {
					t.Fatal(err)
				}
			}
			var result irResult
			// Check both the public JSON envelope and the typed transport model.
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			if len(raw) != 6 || string(raw["diagnostics"]) != "[]" || stderr.Len() != 0 {
				t.Fatal("bad envelope", string(data), stderr.String())
			}
			if err := json.Unmarshal(raw["beforeAnalysis"], &result.BeforeAnalysis); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw["afterAnalysis"], &result.AfterAnalysis); err != nil {
				t.Fatal(err)
			}
			if result.AfterAnalysis[0].Metrics.Instructions >= result.BeforeAnalysis[0].Metrics.Instructions {
				t.Fatal("missing optimization")
			}
		}
	}
}

func TestIRLengthExample(t *testing.T) {
	cmd := NewRootCommand()
	var out, stderr strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"ir", filepath.Join("..", "..", "examples", "hw4", "arrays-length.funny")})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out.String()), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["diagnostics"]) != "[]" || stderr.Len() != 0 {
		t.Fatal("unexpected diagnostics", out.String(), stderr.String())
	}
	if !strings.Contains(out.String(), `"op": "length"`) {
		t.Fatal("missing length instruction")
	}
}

func TestIROptimizationsDisabled(t *testing.T) {
	cmd := NewRootCommand()
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetIn(strings.NewReader("f() returns r: int { r = 2 + 3; }"))
	cmd.SetArgs([]string{"ir", "-", "--opt=false"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out.String()), &raw); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(raw["before"], raw["after"]) {
		t.Fatal("disabled optimizations changed output")
	}
}

func TestIRDiagnostics(t *testing.T) {
	for _, input := range []string{"@", "f() returns r: int { r = ; }", "f() returns r: int { r = unknown; }", "p() => forall(i: int | true)"} {
		cmd := NewRootCommand()
		var out, stderr strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&stderr)
		cmd.SetIn(strings.NewReader(input))
		cmd.SetArgs([]string{"ir", "-"})
		if err := cmd.Execute(); !errors.Is(err, ErrDiagnostics) {
			t.Fatal("missing diagnostic error", err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out.String()), &raw); err != nil {
			t.Fatal(err)
		}
		if string(raw["before"]) != "null" || string(raw["after"]) != "null" || !strings.Contains(stderr.String(), "<stdin>:1:") {
			t.Fatal("bad diagnostic envelope", out.String(), stderr.String())
		}
	}
}
