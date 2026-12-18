// Package semantic resolves names, checks types and annotates the HW2 AST.
package semantic

import (
	"fmt"

	"compiler/internal/ast"
	"compiler/internal/source"
)

type symbol struct {
	name     string
	typ      ast.Type
	span     source.Span
	variable *ast.Variable
	callable bool
	param    bool
}

type scope struct {
	parent *scope
	names  map[string]*symbol
}

func newScope(parent *scope) *scope { return &scope{parent: parent, names: map[string]*symbol{}} }

func (s *scope) lookup(name string) *symbol {
	for ; s != nil; s = s.parent {
		if symbol := s.names[name]; symbol != nil {
			return symbol
		}
	}
	return nil
}

type flow map[*symbol]bool

func (f flow) clone() flow {
	copy := flow{}
	for symbol, initialized := range f {
		copy[symbol] = initialized
	}
	return copy
}

type checker struct{ diagnostics []source.Diagnostic }

// Check annotates program in place. Call it only on a syntactically valid AST.
// Each invocation has fresh scopes and can safely recheck an annotated tree.
func Check(program *ast.Program) []source.Diagnostic {
	c := &checker{diagnostics: []source.Diagnostic{}}
	globals := newScope(nil)
	if program == nil {
		return c.diagnostics
	}
	for _, declaration := range program.Declarations {
		switch n := declaration.(type) {
		case *ast.Function:
			typ := ast.Type{Kind: "func", Parameters: c.annotations(n.Parameters, true), Results: c.annotations(n.Returns, true)}
			n.SetType(typ)
			c.declare(globals, &symbol{name: n.Name, typ: typ, span: n.Span, callable: true})
			c.function(n, globals)
		case *ast.Formula:
			typ := ast.Type{Kind: "func", Parameters: c.annotations(n.Parameters, true), Results: []ast.Type{ast.BoolType}}
			n.SetType(typ)
			c.declare(globals, &symbol{name: n.Name, typ: typ, span: n.Span, callable: true})
			s := newScope(globals)
			state := flow{}
			c.variables(s, n.Parameters, state, true)
			c.markParameters(s, n.Parameters)
			c.expectExpression(n.Body, ast.BoolType, s, state, "formula body")
		}
	}
	return c.diagnostics
}

func (c *checker) report(span source.Span, format string, args ...any) {
	c.diagnostics = append(c.diagnostics, source.Diagnostic{Span: span, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) declare(s *scope, symbol *symbol) bool {
	if previous := s.names[symbol.name]; previous != nil {
		c.report(symbol.span, "duplicate declaration %q (previous declaration at %d:%d)", symbol.name, previous.span.Start.Line, previous.span.Start.Column)
		return false
	}
	s.names[symbol.name] = symbol
	return true
}

func (c *checker) annotations(variables []ast.Variable, required bool) []ast.Type {
	types := make([]ast.Type, len(variables))
	for i := range variables {
		v := &variables[i]
		typ := ast.ErrorType
		switch v.Type {
		case "int":
			typ = ast.IntType
		case "bool":
			typ = ast.BoolType
		case "int[]":
			typ = ast.IntArrayType
		case "":
			if required {
				c.report(v.Span, "explicit type required for %q", v.Name)
			} else {
				typ = ast.UnknownType
			}
		default:
			c.report(v.Span, "unsupported type %q for %q", v.Type, v.Name)
		}
		v.ResolvedType = &typ
		types[i] = typ
	}
	return types
}

func (c *checker) variables(s *scope, variables []ast.Variable, state flow, initialized bool) {
	for i := range variables {
		v := &variables[i]
		symbol := &symbol{name: v.Name, typ: *v.ResolvedType, span: v.Span, variable: v}
		if c.declare(s, symbol) {
			// The compiler initializes every local and result int[] with an
			// empty array at function entry, so array variables are readable.
			state[symbol] = initialized || symbol.typ.Kind == "array"
		}
	}
}

func (c *checker) markParameters(s *scope, parameters []ast.Variable) {
	for i := range parameters {
		if symbol := s.names[parameters[i].Name]; symbol != nil {
			symbol.param = true
		}
	}
}

func (c *checker) function(n *ast.Function, globals *scope) {
	parameters := newScope(globals)
	state := flow{}
	c.variables(parameters, n.Parameters, state, true)
	c.markParameters(parameters, n.Parameters)
	// Preconditions cannot see result variables or locals.
	c.expectExpression(n.Requires, ast.BoolType, parameters, state, "requires")
	c.variables(parameters, n.Returns, state, false)
	// Postconditions describe the final result, not reads at function entry.
	postState := state.clone()
	for symbol := range postState {
		postState[symbol] = true
	}
	c.expectExpression(n.Ensures, ast.BoolType, parameters, postState, "ensures")
	c.annotations(n.Locals, false)
	c.variables(parameters, n.Locals, state, false)
	c.statement(n.Body, parameters, state)
	for i := range n.Locals {
		v := &n.Locals[i]
		if v.ResolvedType.Kind == "unknown" {
			c.report(v.Span, "cannot infer type of local %q: no valid assignment", v.Name)
		}
	}
	for i := range n.Returns {
		v := &n.Returns[i]
		symbol := parameters.names[v.Name]
		if symbol != nil && symbol.variable == v && !state[symbol] {
			c.report(v.Span, "result %q is not assigned on every path", v.Name)
		}
	}
}

func (c *checker) expect(span source.Span, actual, wanted ast.Type, context string) bool {
	if actual.Kind == "error" || wanted.Kind == "error" {
		return false
	}
	if !actual.Equal(wanted) {
		c.report(span, "%s: expected %s, got %s", context, wanted, actual)
		return false
	}
	return true
}

func (c *checker) expectExpression(e ast.Expression, typ ast.Type, s *scope, state flow, context string) bool {
	return c.expect(e.GetSpan(), c.expression(e, s, state), typ, context)
}

func (c *checker) statement(statement ast.Statement, s *scope, state flow) {
	switch n := statement.(type) {
	case *ast.Block:
		block := newScope(s)
		for _, child := range n.Statements {
			c.statement(child, block, state)
		}
	case *ast.Assignment:
		c.assignment(n, s, state)
	case *ast.If:
		c.expectExpression(n.Condition, ast.BoolType, s, state, "if condition")
		thenState, elseState := state.clone(), state.clone()
		c.statement(n.Then, newScope(s), thenState)
		if n.Else != nil {
			c.statement(n.Else, newScope(s), elseState)
		}
		for symbol := range state {
			state[symbol] = thenState[symbol] && elseState[symbol]
		}
	case *ast.While:
		c.expectExpression(n.Condition, ast.BoolType, s, state, "while condition")
		c.expectExpression(n.Invariant, ast.BoolType, s, state, "loop invariant")
		c.statement(n.Body, newScope(s), state.clone())
	case *ast.Assert:
		c.expectExpression(n.Predicate, ast.BoolType, s, state, "assert")
	case *ast.Assume:
		c.expectExpression(n.Predicate, ast.BoolType, s, state, "assume")
	}
}

func (c *checker) assignment(n *ast.Assignment, s *scope, state flow) {
	before := len(c.diagnostics)
	value := c.expression(n.Value, s, state)
	values := []ast.Type{value}
	if value.Kind == "tuple" {
		values = value.Elements
	}
	valid := value.Kind != "error" && len(c.diagnostics) == before
	if valid && len(values) != len(n.Targets) {
		c.report(n.Span, "assignment expects %d value(s), got %d", len(n.Targets), len(values))
		valid = false
	}
	seen := map[string]bool{}
	for i, target := range n.Targets {
		target.SetType(ast.ErrorType)
		if seen[target.Name] {
			c.report(target.Span, "duplicate assignment target %q", target.Name)
			continue
		}
		seen[target.Name] = true
		symbol := s.lookup(target.Name)
		if symbol == nil {
			c.report(target.Span, "unknown name %q (not declared before use)", target.Name)
			continue
		}
		if symbol.callable {
			c.report(target.Span, "cannot assign to function %q", target.Name)
			continue
		}
		if symbol.param {
			c.report(target.Span, "cannot assign to parameter %q", target.Name)
			continue
		}
		if valid {
			if symbol.typ.Kind == "unknown" {
				symbol.typ = values[i]
				typ := symbol.typ
				symbol.variable.ResolvedType = &typ
			}
			if c.expect(target.Span, values[i], symbol.typ, "assignment to "+target.Name) {
				state[symbol] = true
			}
		}
		target.SetType(symbol.typ)
	}
}
