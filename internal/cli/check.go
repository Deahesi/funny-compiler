package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"compiler/internal/ast"
	"compiler/internal/lexer"
	"compiler/internal/parser"
	"compiler/internal/semantic"
	"compiler/internal/source"

	"github.com/spf13/cobra"
)

type checkResult struct {
	AST         *ast.Program        `json:"ast"`
	Diagnostics []source.Diagnostic `json:"diagnostics"`
}

func newCheckCommand() *cobra.Command {
	var outputPath string

	cmd := &cobra.Command{
		Use:   "check <file|->",
		Short: "Check source and export its typed AST and diagnostics as JSON",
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

			_, minimal, err := lexer.Build()
			if err != nil {
				return fmt.Errorf("build lexer: %w", err)
			}
			result := checkResult{Diagnostics: []source.Diagnostic{}}
			tokens, err := lexer.Scan(minimal, string(input))
			if err != nil {
				var diagnostic *source.Diagnostic
				if !errors.As(err, &diagnostic) {
					return fmt.Errorf("scan %q: %w", filename, err)
				}
				result.Diagnostics = append(result.Diagnostics, *diagnostic)
			} else {
				program, diagnostics := parser.ParseForCheck(tokens)
				result.AST = program
				result.Diagnostics = append(result.Diagnostics, diagnostics...)
				if len(diagnostics) == 0 {
					result.Diagnostics = append(result.Diagnostics, semantic.Check(program)...)
				}
			}

			for i := range result.Diagnostics {
				if err := writeParseDiagnostic(cmd.ErrOrStderr(), filename, &result.Diagnostics[i]); err != nil {
					return err
				}
			}

			data, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("encode check result: %w", err)
			}
			data = append(data, '\n')
			if cmd.Flags().Changed("out") {
				if err := os.WriteFile(outputPath, data, 0o644); err != nil {
					return fmt.Errorf("write check result to %q: %w", outputPath, err)
				}
			} else if err := writeParseOutput(cmd.OutOrStdout(), data); err != nil {
				return fmt.Errorf("write check result: %w", err)
			}

			if len(result.Diagnostics) > 0 {
				return ErrDiagnostics
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&outputPath, "out", "o", "", "Output file for the JSON check result (stdout by default)")
	return cmd
}
