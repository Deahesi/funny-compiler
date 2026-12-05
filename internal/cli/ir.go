package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"compiler/internal/ir"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/source"
	"github.com/spf13/cobra"
)

type irResult struct {
	Before         *ir.Program         `json:"before"`
	After          *ir.Program         `json:"after"`
	BeforeAnalysis []ir.Analysis       `json:"beforeAnalysis"`
	AfterAnalysis  []ir.Analysis       `json:"afterAnalysis"`
	Options        ir.Options          `json:"options"`
	Diagnostics    []source.Diagnostic `json:"diagnostics"`
}

func newIRCommand() *cobra.Command {
	var outputPath string
	enabled := true
	options := ir.DefaultOptions()
	cmd := &cobra.Command{
		Use:   "ir <file|->",
		Short: "Generate IR, optimize it and analyze CFG/liveness/register conflicts",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filename := args[0]
			var input []byte
			var err error
			if filename == "-" {
				filename = "<stdin>"
				input, err = io.ReadAll(cmd.InOrStdin())
			} else {
				input, err = os.ReadFile(filename)
			}
			if err != nil {
				return fmt.Errorf("read %q: %w", filename, err)
			}
			_, dfa, err := lexer.Build()
			if err != nil {
				return fmt.Errorf("build lexer: %w", err)
			}
			active := options
			if !enabled {
				active = ir.Options{}
			}
			result := irResult{Options: active, Diagnostics: []source.Diagnostic{}, BeforeAnalysis: []ir.Analysis{}, AfterAnalysis: []ir.Analysis{}}
			tokens, err := lexer.Scan(dfa, string(input))
			if err != nil {
				var diagnostic *source.Diagnostic
				if !errors.As(err, &diagnostic) {
					return err
				}
				result.Diagnostics = append(result.Diagnostics, *diagnostic)
			} else {
				program, ds := parser.ParseForCheck(tokens)
				result.Diagnostics = append(result.Diagnostics, ds...)
				if len(ds) == 0 {
					result.Before, ds = ir.Generate(program)
					result.Diagnostics = append(result.Diagnostics, ds...)
				}
				if len(result.Diagnostics) == 0 {
					result.After = ir.Optimize(result.Before, active)
					result.BeforeAnalysis = ir.Analyze(result.Before)
					result.AfterAnalysis = ir.Analyze(result.After)
				}
			}
			for i := range result.Diagnostics {
				if err := writeParseDiagnostic(cmd.ErrOrStderr(), filename, &result.Diagnostics[i]); err != nil {
					return err
				}
			}
			data, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("encode IR: %w", err)
			}
			data = append(data, '\n')
			if cmd.Flags().Changed("out") {
				err = os.WriteFile(outputPath, data, 0o644)
			} else {
				err = writeParseOutput(cmd.OutOrStdout(), data)
			}
			if err != nil {
				return fmt.Errorf("write IR: %w", err)
			}
			if len(result.Diagnostics) > 0 {
				return ErrDiagnostics
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&outputPath, "out", "o", "", "Output file (stdout by default)")
	cmd.Flags().BoolVar(&enabled, "opt", true, "Enable optimizations (use --opt=false to disable all)")
	cmd.Flags().BoolVar(&options.Constants, "const", true, "Local constant propagation and folding")
	cmd.Flags().BoolVar(&options.Algebra, "algebra", true, "Algebraic simplifications")
	cmd.Flags().BoolVar(&options.DCE, "dce", true, "Dead code elimination with CFG liveness")
	return cmd
}
