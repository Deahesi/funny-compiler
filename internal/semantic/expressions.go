package semantic

import "compiler/internal/ast"

func (c *checker) expression(e ast.Expression, s *scope, state flow) ast.Type {
	before := len(c.diagnostics)
	typ := c.expressionType(e, s, state)
	// A malformed expression must never serve as evidence for local inference.
	if len(c.diagnostics) != before {
		typ = ast.ErrorType
	}
	e.SetType(typ)
	return typ
}

func (c *checker) expressionType(e ast.Expression, s *scope, state flow) ast.Type {
	switch n := e.(type) {
	case *ast.Integer:
		return ast.IntType
	case *ast.Boolean:
		return ast.BoolType
	case *ast.Identifier:
		symbol := s.lookup(n.Name)
		if symbol == nil {
			c.report(n.Span, "unknown name %q (not declared before use)", n.Name)
			return ast.ErrorType
		}
		if symbol.callable {
			c.report(n.Span, "function %q must be called; function values are not supported", n.Name)
			return ast.ErrorType
		}
		if !state[symbol] {
			c.report(n.Span, "variable %q used before initialization", n.Name)
			return ast.ErrorType
		}
		return symbol.typ
	case *ast.Group:
		return c.expression(n.Expression, s, state)
	case *ast.Unary:
		operand := c.expression(n.Operand, s, state)
		typ := ast.IntType
		if n.Operator == "not" {
			typ = ast.BoolType
		}
		c.expect(n.Operand.GetSpan(), operand, typ, "operand of "+n.Operator)
		if operand.Kind == "error" {
			return ast.ErrorType
		}
		return typ
	case *ast.Binary:
		left := c.expression(n.Left, s, state)
		right := c.expression(n.Right, s, state)
		switch n.Operator {
		case "+", "-", "*", "/":
			c.expect(n.Left.GetSpan(), left, ast.IntType, "left operand of "+n.Operator)
			c.expect(n.Right.GetSpan(), right, ast.IntType, "right operand of "+n.Operator)
			if left.Kind == "error" || right.Kind == "error" {
				return ast.ErrorType
			}
			return ast.IntType
		case "<", "<=", ">", ">=":
			c.expect(n.Left.GetSpan(), left, ast.IntType, "left operand of "+n.Operator)
			c.expect(n.Right.GetSpan(), right, ast.IntType, "right operand of "+n.Operator)
		case "and", "or", "->":
			c.expect(n.Left.GetSpan(), left, ast.BoolType, "left operand of "+n.Operator)
			c.expect(n.Right.GetSpan(), right, ast.BoolType, "right operand of "+n.Operator)
		case "==", "!=":
			if left.Kind != "error" && right.Kind != "error" {
				if left.Kind != "int" && left.Kind != "bool" {
					c.report(n.Left.GetSpan(), "operator %s requires int or bool operands, got %s", n.Operator, left)
				} else {
					c.expect(n.Right.GetSpan(), right, left, "right operand of "+n.Operator)
				}
			}
		default:
			c.report(n.Span, "unsupported operator %q", n.Operator)
		}
		if left.Kind == "error" || right.Kind == "error" {
			return ast.ErrorType
		}
		return ast.BoolType
	case *ast.Call:
		return c.call(n, s, state)
	case *ast.Index:
		array := c.expression(n.Array, s, state)
		index := c.expression(n.Index, s, state)
		c.expect(n.Array.GetSpan(), array, ast.IntArrayType, "indexed expression")
		c.expect(n.Index.GetSpan(), index, ast.IntType, "array index")
		if array.Kind == "error" || index.Kind == "error" {
			return ast.ErrorType
		}
		return ast.IntType
	case *ast.ArrayUpdate:
		array := c.expression(n.Array, s, state)
		index := c.expression(n.Index, s, state)
		value := c.expression(n.Value, s, state)
		c.expect(n.Array.GetSpan(), array, ast.IntArrayType, "updated array")
		c.expect(n.Index.GetSpan(), index, ast.IntType, "array index")
		c.expect(n.Value.GetSpan(), value, ast.IntType, "array element")
		if array.Kind == "error" || index.Kind == "error" || value.Kind == "error" {
			return ast.ErrorType
		}
		return ast.IntArrayType
	case *ast.Quantifier:
		// The bound variable belongs to this quantifier only and may shadow an
		// enclosing name without changing its type or initialization state.
		variables := []ast.Variable{n.Variable}
		c.annotations(variables, true)
		n.Variable = variables[0]
		nested := newScope(s)
		boundState := state.clone()
		c.variables(nested, variables, boundState, true)
		body := c.expression(n.Body, nested, boundState)
		c.expect(n.Body.GetSpan(), body, ast.BoolType, "quantifier body")
		if body.Kind == "error" {
			return ast.ErrorType
		}
		return ast.BoolType
	default:
		c.report(e.GetSpan(), "unsupported expression")
		return ast.ErrorType
	}
}

func (c *checker) call(n *ast.Call, s *scope, state flow) ast.Type {
	arguments := make([]ast.Type, len(n.Arguments))
	for i, argument := range n.Arguments {
		arguments[i] = c.expression(argument, s, state)
	}
	symbol := s.lookup(n.Name)
	if symbol == nil {
		if n.Name == "length" {
			if len(arguments) != 1 {
				c.report(n.Span, "call to %q expects 1 argument(s), got %d", n.Name, len(arguments))
				return ast.ErrorType
			}
			if arguments[0].Kind == "error" {
				return ast.ErrorType
			}
			if arguments[0].Kind != "array" {
				c.report(n.Arguments[0].GetSpan(), "length expects 1 array argument")
				return ast.ErrorType
			}
			return ast.IntType
		}
		c.report(n.Span, "unknown function %q (not declared before use)", n.Name)
		return ast.ErrorType
	}
	if !symbol.callable {
		c.report(n.Span, "%q is not callable (type %s)", n.Name, symbol.typ)
		return ast.ErrorType
	}
	if len(arguments) != len(symbol.typ.Parameters) {
		c.report(n.Span, "call to %q expects %d argument(s), got %d", n.Name, len(symbol.typ.Parameters), len(arguments))
	}
	for i, actual := range arguments {
		if i < len(symbol.typ.Parameters) {
			c.expect(n.Arguments[i].GetSpan(), actual, symbol.typ.Parameters[i], "argument to "+n.Name)
		}
	}
	for _, argument := range arguments {
		if argument.Kind == "error" {
			return ast.ErrorType
		}
	}
	results := symbol.typ.Results
	if len(results) == 1 {
		return results[0]
	}
	return ast.Type{Kind: "tuple", Elements: results}
}
