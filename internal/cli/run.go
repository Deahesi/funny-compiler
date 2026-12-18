package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"
)

func findRuntimeJar() string {
	dir, err := os.Getwd()
	if err == nil {
		for {
			candidate := filepath.Join(dir, "runtime", "funny-runtime.jar")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return filepath.Join("runtime", "funny-runtime.jar")
}

func newRunCommand() *cobra.Command {
	var outDir, class, entry, argsText, classpath string
	var runtimeAsserts, optimize bool
	cmd := &cobra.Command{
		Use:   "run <file|->",
		Short: "Compile Funny source and run it on the JVM",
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
			if _, err := exec.LookPath("java"); err != nil {
				return fmt.Errorf("run: java not found in PATH (install JDK 8+): %w", err)
			}
			dir := outDir
			cleanup := false
			if dir == "" {
				dir, err = os.MkdirTemp("", "funny-run-*")
				if err != nil {
					return fmt.Errorf("run: create temp dir: %w", err)
				}
				cleanup = true
			}
			if cleanup {
				defer os.RemoveAll(dir)
			}
			if err := writeClassFiles(dir, files); err != nil {
				return err
			}
			jar := classpath
			if jar == "" {
				jar = findRuntimeJar()
				if _, err := os.Stat(jar); err != nil {
					return fmt.Errorf("run: runtime jar %q not found; build it with `sh runtime/build.sh` or pass --classpath: %w", jar, err)
				}
			} else if abs, err := filepath.Abs(jar); err == nil {
				jar = abs
			}
			cp := dir + string(os.PathListSeparator) + jar
			javaCmd := exec.Command("java", "-cp", cp, "Main")
			javaCmd.Stdout = cmd.OutOrStdout()
			javaCmd.Stderr = cmd.ErrOrStderr()
			if err := javaCmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					code := exitErr.ExitCode()
					if code < 0 {
						code = 1
					}
					return &ExitError{Code: code}
				}
				return fmt.Errorf("run java: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&outDir, "out", "o", "", "Directory for generated classes (temporary directory by default)")
	cmd.Flags().StringVar(&class, "class", "", "Module class name (derived from the source file name by default)")
	cmd.Flags().StringVar(&entry, "entry", "", "Entry function for Main (defaults to main)")
	cmd.Flags().StringVar(&argsText, "args", "", "Comma-separated entry arguments (e.g. \"1,true\")")
	cmd.Flags().BoolVar(&runtimeAsserts, "runtime-asserts", false, "Insert runtime checks for assert/assume")
	cmd.Flags().BoolVar(&optimize, "opt", true, "Enable IR optimizations (use --opt=false to disable)")
	cmd.Flags().StringVar(&classpath, "classpath", "", "Path to funny-runtime.jar")
	return cmd
}
