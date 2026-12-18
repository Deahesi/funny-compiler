package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/source"
	"compiler/internal/tv"

	"github.com/spf13/cobra"
)

type tvOutputFile struct {
	function string
	label    string
	path     string
}

func newValidateCommand() *cobra.Command {
	var outDir string
	var corrupt, optimize bool
	cmd := &cobra.Command{
		Use:   "validate <file|->",
		Short: "Translation validation: emit and check SMT-LIB for optimized IR blocks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			label, input, err := readSource(cmd, args[0])
			if err != nil {
				return err
			}
			_, dfa, err := lexer.Build()
			if err != nil {
				return fmt.Errorf("build lexer: %w", err)
			}
			var diagnostics []source.Diagnostic
			tokens, err := lexer.Scan(dfa, string(input))
			if err != nil {
				var diagnostic *source.Diagnostic
				if !errors.As(err, &diagnostic) {
					return fmt.Errorf("scan %q: %w", label, err)
				}
				diagnostics = append(diagnostics, *diagnostic)
			} else {
				astProgram, ds := parser.ParseForCheck(tokens)
				diagnostics = append(diagnostics, ds...)
				if len(ds) == 0 {
					irProgram, ds := ir.Generate(astProgram)
					diagnostics = append(diagnostics, ds...)
					if len(ds) == 0 {
						before := ir.Clone(irProgram)
						var after *ir.Program
						if optimize {
							after = ir.Optimize(before, ir.DefaultOptions())
						} else {
							after = ir.Clone(before)
						}
						if corrupt {
							if !tv.Corrupt(before, after) {
								return fmt.Errorf("validate: --corrupt: no x+0 -> x rule found to corrupt")
							}
						}
						return runValidation(cmd, before, after, outDir)
					}
				}
			}
			if err := emitDiagnostics(cmd, label, diagnostics); err != nil {
				return err
			}
			if len(diagnostics) > 0 {
				return ErrDiagnostics
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&outDir, "out", "o", ".", "Output directory for generated .smt2 files")
	cmd.Flags().BoolVar(&corrupt, "corrupt", false, "Intentionally corrupt x+0 -> x to x+1 (expect sat counterexample)")
	cmd.Flags().BoolVar(&optimize, "opt", true, "Validate optimized IR (use --opt=false for an identity transformation)")
	return cmd
}

func runValidation(cmd *cobra.Command, before, after *ir.Program, outDir string) error {
	out := cmd.OutOrStdout()
	afterBlocks := map[string]map[string]*ir.Block{}
	for _, f := range after.Functions {
		blocks := map[string]*ir.Block{}
		for _, b := range f.Blocks {
			blocks[b.Label] = b
		}
		afterBlocks[f.Name] = blocks
	}

	if outDir == "" {
		outDir = "."
	}
	var files []tvOutputFile
	for _, f := range before.Functions {
		blocks := afterBlocks[f.Name]
		for _, beforeBlock := range f.Blocks {
			afterBlock := blocks[beforeBlock.Label]
			if afterBlock == nil {
				fmt.Fprintf(out, "%s/%s: skipped (block missing after optimization)\n", f.Name, beforeBlock.Label)
				continue
			}
			smt, ok := tv.Emit(beforeBlock, afterBlock, f.Types)
			if !ok {
				fmt.Fprintf(out, "%s/%s: skipped (unsupported fragment)\n", f.Name, beforeBlock.Label)
				continue
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return fmt.Errorf("validate: create output directory %q: %w", outDir, err)
			}
			path := filepath.Join(outDir, fmt.Sprintf("%s_%s.smt2", f.Name, beforeBlock.Label))
			if err := os.WriteFile(path, []byte(smt), 0o644); err != nil {
				return fmt.Errorf("validate: write %q: %w", path, err)
			}
			files = append(files, tvOutputFile{function: f.Name, label: beforeBlock.Label, path: path})
		}
	}
	if len(files) == 0 {
		fmt.Fprintln(out, "validate: no supported straight-line fragments")
		return nil
	}
	if !tv.Available() {
		for _, f := range files {
			fmt.Fprintf(out, "%s/%s: wrote %s\n", f.function, f.label, f.path)
		}
		fmt.Fprintf(out, "z3 not found in PATH; install it (brew install z3) and run: z3 %s\n", files[0].path)
		return nil
	}
	counterexamples := 0
	for _, f := range files {
		status, model, err := tv.Check([]string{f.path})
		if err != nil {
			return fmt.Errorf("validate %s/%s: %w", f.function, f.label, err)
		}
		switch status {
		case "unsat":
			fmt.Fprintf(out, "%s/%s: unsat (equivalent)\n", f.function, f.label)
		case "sat":
			counterexamples++
			compact := strings.Join(strings.Fields(model), " ")
			if compact == "" {
				compact = "<no model>"
			}
			fmt.Fprintf(out, "%s/%s: sat (COUNTEREXAMPLE: %s)\n", f.function, f.label, compact)
		default:
			return fmt.Errorf("validate %s/%s: unexpected z3 status %q", f.function, f.label, status)
		}
	}
	if counterexamples > 0 {
		return fmt.Errorf("validate: translation validation found %d counterexample(s)", counterexamples)
	}
	return nil
}
