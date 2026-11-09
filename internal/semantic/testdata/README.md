# HW3 semantic fixtures

Tests scan and parse each `.funny` input with `lexer.Scan` and
`parser.ParseForCheck` before invoking `semantic.Check`. Paired
`.diagnostics.json` files contain handwritten, ordered lists of expected messages;
they are not generated snapshots of the implementation.

- `features.funny`: valid int/bool/int[] signatures, a bool formula, a mixed tuple
  return, local inference, array copy/update, all statement and expression kinds,
  explicit contracts, nested quantifiers and definite assignment in both branches.
- `errors.funny`: independent contract, inference, assignment, condition,
  invariant, argument, quantifier and result-initialization errors, followed by a
  second declaration to check continued analysis.

Inline tests additionally pin exact diagnostic spans/text (LF and CRLF), operand
matrices, scopes/shadowing, declaration order, flow joins, recovery of inference
after invalid RHSs, annotations of invalid trees and repeat-check determinism.

Run from the module root: `go test ./internal/semantic`.
