package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"compiler/internal/ir"
	"compiler/internal/jvm"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/source"

	"github.com/spf13/cobra"
)

type compileConfig struct {
	class          string
	entry          string
	args           []string
	runtimeAsserts bool
	optimize       bool
}

// ExitError carries a child process exit status without printing an extra
// error line; main uses it to propagate the JVM exit code.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }
func (e *ExitError) ExitCode() int { return e.Code }

func splitArgs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	result := make([]string, len(parts))
	for i, part := range parts {
		result[i] = strings.TrimSpace(part)
	}
	return result
}

func defaultClassName(label string) string {
	if label == "<stdin>" || label == "" {
		return "Module"
	}
	base := filepath.Base(label)
	if ext := filepath.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	if base == "" {
		return "Module"
	}
	var b strings.Builder
	for i := 0; i < len(base); i++ {
		c := base[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			b.WriteByte('_')
		} else {
			b.WriteByte(c)
		}
	}
	name := b.String()
	if name == "" {
		return "Module"
	}
	first := name[0]
	if first >= '0' && first <= '9' {
		name = "_" + name
	}
	return name
}

func compileToClasses(input []byte, sourceName string, cfg compileConfig) (map[string][]byte, []source.Diagnostic, error) {
	_, dfa, err := lexer.Build()
	if err != nil {
		return nil, nil, fmt.Errorf("build lexer: %w", err)
	}
	tokens, err := lexer.Scan(dfa, string(input))
	if err != nil {
		var diagnostic *source.Diagnostic
		if !errors.As(err, &diagnostic) {
			return nil, nil, fmt.Errorf("scan %q: %w", sourceName, err)
		}
		return nil, []source.Diagnostic{*diagnostic}, nil
	}
	program, diagnostics := parser.ParseForCheck(tokens)
	if len(diagnostics) != 0 {
		return nil, diagnostics, nil
	}
	irProgram, diagnostics := ir.Generate(program)
	if len(diagnostics) != 0 {
		return nil, diagnostics, nil
	}
	if cfg.optimize {
		irProgram = ir.Optimize(irProgram, ir.DefaultOptions())
	}
	files, diagnostics := jvm.Generate(irProgram, jvm.Options{
		Class:          cfg.class,
		Entry:          cfg.entry,
		Args:           cfg.args,
		RuntimeAsserts: cfg.runtimeAsserts,
	})
	if len(diagnostics) != 0 {
		return nil, diagnostics, nil
	}
	return files, nil, nil
}

func readSource(cmd *cobra.Command, arg string) (string, []byte, error) {
	if arg == "-" {
		input, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return "<stdin>", nil, fmt.Errorf("read %q: %w", "<stdin>", err)
		}
		return "<stdin>", input, nil
	}
	input, err := os.ReadFile(arg)
	if err != nil {
		return arg, nil, fmt.Errorf("read %q: %w", arg, err)
	}
	return arg, input, nil
}

func emitDiagnostics(cmd *cobra.Command, label string, diagnostics []source.Diagnostic) error {
	for i := range diagnostics {
		if err := writeParseDiagnostic(cmd.ErrOrStderr(), label, &diagnostics[i]); err != nil {
			return err
		}
	}
	return nil
}

func writeClassFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create class directory %q: %w", dir, err)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return fmt.Errorf("write class file %q: %w", path, err)
		}
	}
	return nil
}

func newCompileCommand() *cobra.Command {
	var outDir, class, entry, argsText string
	var runtimeAsserts, optimize bool
	cmd := &cobra.Command{
		Use:   "compile <file|->",
		Short: "Compile Funny source to JVM class files",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			label, input, err := readSource(cmd, args[0])
			if err != nil {
				return err
			}
			cfg := compileConfig{
				class:          class,
				entry:          entry,
				args:           splitArgs(argsText),
				runtimeAsserts: runtimeAsserts,
				optimize:       optimize,
			}
			if cfg.class == "" {
				cfg.class = defaultClassName(label)
			}
			files, diagnostics, err := compileToClasses(input, label, cfg)
			if err != nil {
				return err
			}
			if err := emitDiagnostics(cmd, label, diagnostics); err != nil {
				return err
			}
			if len(diagnostics) > 0 {
				return ErrDiagnostics
			}
			return writeClassFiles(outDir, files)
		},
	}
	cmd.Flags().StringVarP(&outDir, "out", "o", ".", "Output directory for .class files")
	cmd.Flags().StringVar(&class, "class", "", "Module class name (derived from the source file name by default)")
	cmd.Flags().StringVar(&entry, "entry", "", "Entry function for Main (defaults to main)")
	cmd.Flags().StringVar(&argsText, "args", "", "Comma-separated entry arguments (e.g. \"1,true\")")
	cmd.Flags().BoolVar(&runtimeAsserts, "runtime-asserts", false, "Insert runtime checks for assert/assume")
	cmd.Flags().BoolVar(&optimize, "opt", true, "Enable IR optimizations (use --opt=false to disable)")
	return cmd
}
