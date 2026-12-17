package ir

import (
	"compiler/internal/ast"
	"compiler/internal/semantic"
	"compiler/internal/source"
	"encoding/json"
	"fmt"
)

type builder struct {
	f           *Function
	block       *Block
	temp        int
	declared    map[string]bool
	diagnostics []source.Diagnostic
}

// Generate accepts an HW3 AST. It rechecks it so invalid or stale annotations
// cannot silently produce executable code. The source tree is only reannotated.
func Generate(p *ast.Program) (*Program, []source.Diagnostic) {
	if p == nil {
		return nil, []source.Diagnostic{{Message: "IR requires a program"}}
	}
	if ds := semantic.Check(p); len(ds) != 0 {
		return nil, ds
	}
	out := &Program{Functions: []*Function{}}
	declared := map[string]bool{}
	for _, decl := range p.Declarations {
		switch n := decl.(type) {
		case *ast.Function:
			declared[n.Name] = true
		case *ast.Formula:
			declared[n.Name] = true
		}
	}
	diagnostics := []source.Diagnostic{}
	for _, decl := range p.Declarations {
		b := &builder{declared: declared, f: &Function{Types: map[string]ast.Type{}, Parameters: []string{}, Results: []ast.Type{}, Blocks: []*Block{}}}
		b.block = b.newBlock()
		switch n := decl.(type) {
		case *ast.Function:
			b.f.Name = n.Name
			b.variables(n.Parameters, true)
			b.variables(n.Returns, false)
			b.variables(n.Locals, false)
			for _, v := range n.Returns {
				b.f.Results = append(b.f.Results, *v.ResolvedType)
			}
			b.contract("requires", b.block.Label, n.Requires)
			b.contract("ensures", "", n.Ensures)
			b.statement(n.Body)
			args := []Operand{}
			for _, v := range n.Returns {
				args = append(args, Ref("v:"+v.Name))
			}
			b.block.Terminator = Terminator{Op: "return", Args: args}
		case *ast.Formula:
			b.f.Name = n.Name
			b.variables(n.Parameters, true)
			b.f.Results = []ast.Type{ast.BoolType}
			value := b.expression(n.Body)
			b.block.Terminator = Terminator{Op: "return", Args: value}
		}
		out.Functions = append(out.Functions, b.f)
		diagnostics = append(diagnostics, b.diagnostics...)
	}
	if len(diagnostics) != 0 {
		return nil, diagnostics
	}
	return out, diagnostics
}

func (b *builder) variables(vs []ast.Variable, params bool) {
	for _, v := range vs {
		name := "v:" + v.Name
		b.f.Types[name] = *v.ResolvedType
		if params {
			b.f.Parameters = append(b.f.Parameters, name)
		}
	}
}

func (b *builder) contract(kind, block string, expression ast.Expression) {
	data, err := json.Marshal(expression)
	if err != nil {
		b.diagnostics = append(b.diagnostics, source.Diagnostic{Span: expression.GetSpan(), Message: "encode contract: " + err.Error()})
		return
	}
	b.f.Contracts = append(b.f.Contracts, Contract{Kind: kind, Block: block, Expression: data})
}
func (b *builder) newBlock() *Block {
	n := &Block{Label: fmt.Sprintf("b%d", len(b.f.Blocks)), Instructions: []Instruction{}}
	b.f.Blocks = append(b.f.Blocks, n)
	return n
}
func (b *builder) temporary(t ast.Type) string {
	name := fmt.Sprintf("t%d", b.temp)
	b.temp++
	b.f.Types[name] = t
	return name
}
func (b *builder) emit(i Instruction) { b.block.Instructions = append(b.block.Instructions, i) }
func (b *builder) jump(target *Block) {
	b.block.Terminator = Terminator{Op: "jump", Targets: []string{target.Label}}
}
func (b *builder) value(e ast.Expression) Operand { return b.expression(e)[0] }
func (b *builder) expression(e ast.Expression) []Operand {
	span := e.GetSpan()
	typ := *e.GetType()
	switch n := e.(type) {
	case *ast.Integer:
		if _, ok := parseInt32(n.Value); !ok {
			b.diagnostics = append(b.diagnostics, source.Diagnostic{Span: span, Message: fmt.Sprintf("integer literal %s is out of int32 range", n.Value)})
		}
		return []Operand{Int(n.Value)}
	case *ast.Unary:
		if n.Operator == "-" {
			if lit, ok := n.Operand.(*ast.Integer); ok {
				text := "-" + lit.Value
				v, ok := parseInt32(text)
				if !ok {
					b.diagnostics = append(b.diagnostics, source.Diagnostic{Span: span, Message: fmt.Sprintf("integer literal %s is out of int32 range", text)})
					return []Operand{Int("0")}
				}
				return []Operand{Int(formatInt32(v))}
			}
		}
	case *ast.Boolean:
		return []Operand{Bool(n.Value)}
	case *ast.Identifier:
		return []Operand{Ref("v:" + n.Name)}
	case *ast.Group:
		return b.expression(n.Expression)
	case *ast.Quantifier:
		b.diagnostics = append(b.diagnostics, source.Diagnostic{Span: span, Message: "unbounded quantifier is not executable in IR; quantifiers are supported only in contract metadata"})
		return []Operand{Bool(false)}
	case *ast.Binary:
		if n.Operator == "and" || n.Operator == "or" || n.Operator == "->" {
			return []Operand{b.logical(n)}
		}
	}
	i := Instruction{Span: span}
	switch n := e.(type) {
	case *ast.Unary:
		i.Op, i.Operator, i.Args = "unary", n.Operator, []Operand{b.value(n.Operand)}
	case *ast.Binary:
		left := b.value(n.Left)
		right := b.value(n.Right)
		i.Op, i.Operator, i.Args = "binary", n.Operator, []Operand{left, right}
	case *ast.Call:
		if n.Name == "length" && !b.declared["length"] && len(n.Arguments) == 1 {
			i.Op = "length"
			i.Args = []Operand{b.value(n.Arguments[0])}
		} else {
			i.Op, i.Callee = "call", n.Name
			for _, a := range n.Arguments {
				i.Args = append(i.Args, b.value(a))
			}
		}
	case *ast.Index:
		array := b.value(n.Array)
		index := b.value(n.Index)
		i.Op, i.Args = "index", []Operand{array, index}
	case *ast.ArrayUpdate:
		array := b.value(n.Array)
		index := b.value(n.Index)
		value := b.value(n.Value)
		i.Op, i.Args = "update", []Operand{array, index, value}
	}
	types := []ast.Type{typ}
	if typ.Kind == "tuple" {
		types = typ.Elements
	}
	values := []Operand{}
	for _, t := range types {
		name := b.temporary(t)
		i.Dests = append(i.Dests, name)
		values = append(values, Ref(name))
	}
	b.emit(i)
	return values
}

func (b *builder) logical(n *ast.Binary) Operand {
	left := b.value(n.Left)
	rhs, shortcut, join := b.newBlock(), b.newBlock(), b.newBlock()
	targets := []string{rhs.Label, shortcut.Label}
	if n.Operator == "or" {
		targets[0], targets[1] = targets[1], targets[0]
	}
	b.block.Terminator = Terminator{Op: "branch", Args: []Operand{left}, Targets: targets}
	result := b.temporary(ast.BoolType)
	b.block = shortcut
	b.emit(Instruction{Op: "move", Dests: []string{result}, Args: []Operand{Bool(n.Operator != "and")}, Span: n.Span})
	b.jump(join)
	b.block = rhs
	right := b.value(n.Right)
	b.emit(Instruction{Op: "move", Dests: []string{result}, Args: []Operand{right}, Span: n.Span})
	b.jump(join)
	b.block = join
	return Ref(result)
}

func (b *builder) statement(s ast.Statement) {
	switch n := s.(type) {
	case *ast.Block:
		for _, child := range n.Statements {
			b.statement(child)
		}
	case *ast.Assignment:
		values := b.expression(n.Value)
		for i, target := range n.Targets {
			b.emit(Instruction{Op: "move", Dests: []string{"v:" + target.Name}, Args: []Operand{values[i]}, Span: n.Span})
		}
	case *ast.If:
		condition := b.value(n.Condition)
		then, otherwise, join := b.newBlock(), b.newBlock(), b.newBlock()
		b.block.Terminator = Terminator{Op: "branch", Args: []Operand{condition}, Targets: []string{then.Label, otherwise.Label}}
		b.block = then
		b.statement(n.Then)
		b.jump(join)
		b.block = otherwise
		if n.Else != nil {
			b.statement(n.Else)
		}
		b.jump(join)
		b.block = join
	case *ast.While:
		header, body, exit := b.newBlock(), b.newBlock(), b.newBlock()
		b.jump(header)
		b.block = header
		b.contract("invariant", header.Label, n.Invariant)
		condition := b.value(n.Condition)
		b.block.Terminator = Terminator{Op: "branch", Args: []Operand{condition}, Targets: []string{body.Label, exit.Label}}
		b.block = body
		b.statement(n.Body)
		b.jump(header)
		b.block = exit
	case *ast.Assert:
		value := b.value(n.Predicate)
		b.emit(Instruction{Op: "assert", Args: []Operand{value}, Span: n.Span})
	case *ast.Assume:
		value := b.value(n.Predicate)
		b.emit(Instruction{Op: "assume", Args: []Operand{value}, Span: n.Span})
	}
}
