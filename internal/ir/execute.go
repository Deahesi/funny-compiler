package ir

import (
	"fmt"
	"math/big"
)

// Value is an interpreter value. Integers are immutable decimal strings;
// arrays have value semantics and update always allocates a copy.
type Value struct {
	Kind    string   `json:"kind"`
	Integer string   `json:"integer,omitempty"`
	Boolean bool     `json:"boolean,omitempty"`
	Array   []string `json:"array,omitempty"`
}

func Integer(v int64) Value { return Value{Kind: "int", Integer: fmt.Sprint(v)} }
func Boolean(v bool) Value  { return Value{Kind: "bool", Boolean: v} }
func Array(v ...int64) Value {
	a := Value{Kind: "array", Array: []string{}}
	for _, x := range v {
		a.Array = append(a.Array, fmt.Sprint(x))
	}
	return a
}

func scalar(v Value) Operand {
	if v.Kind == "bool" {
		return Bool(v.Boolean)
	}
	return Int(v.Integer)
}
func constant(a Operand) (Value, error) {
	switch a.Kind {
	case "int":
		if _, ok := new(big.Int).SetString(a.Value, 10); ok {
			return Value{Kind: "int", Integer: a.Value}, nil
		}
	case "bool":
		if a.Value == "true" || a.Value == "false" {
			return Boolean(a.Value == "true"), nil
		}
	}
	return Value{}, fmt.Errorf("invalid constant %+v", a)
}

type machine struct {
	functions map[string]*Function
	remaining int
}

// Execute is a reference interpreter for equivalence tests, not a JVM backend.
// All calls share one instruction budget; recursion is additionally bounded.
func Execute(p *Program, function string, args []Value, maxSteps int) ([]Value, error) {
	if maxSteps <= 0 {
		return nil, fmt.Errorf("instruction budget must be positive")
	}
	m := &machine{functions: map[string]*Function{}, remaining: maxSteps}
	for _, f := range p.Functions {
		m.functions[f.Name] = f
	}
	return m.call(function, args, 0)
}

func (m *machine) call(name string, args []Value, depth int) ([]Value, error) {
	if depth >= 256 {
		return nil, fmt.Errorf("maximum call depth exceeded")
	}
	f := m.functions[name]
	if f == nil {
		return nil, fmt.Errorf("unknown function %q", name)
	}
	if len(args) != len(f.Parameters) {
		return nil, fmt.Errorf("wrong argument count for %q", name)
	}
	env := map[string]Value{}
	for i, v := range args {
		if v.Kind != f.Types[f.Parameters[i]].Kind {
			return nil, fmt.Errorf("wrong argument type for %q", name)
		}
		env[f.Parameters[i]] = v
	}
	blocks := map[string]*Block{}
	for _, b := range f.Blocks {
		blocks[b.Label] = b
	}
	if len(f.Blocks) == 0 {
		return nil, fmt.Errorf("function %q has no entry", name)
	}
	label := f.Blocks[0].Label
	read := func(as []Operand) ([]Value, error) {
		out := []Value{}
		for _, a := range as {
			var v Value
			var err error
			if a.Kind == "ref" {
				var ok bool
				v, ok = env[a.Value]
				if !ok {
					err = fmt.Errorf("uninitialized storage %q", a.Value)
				}
			} else {
				v, err = constant(a)
			}
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	for {
		b := blocks[label]
		if b == nil {
			return nil, fmt.Errorf("unknown block %q", label)
		}
		for _, i := range b.Instructions {
			if m.remaining <= 0 {
				return nil, fmt.Errorf("instruction budget exceeded")
			}
			m.remaining--
			vs, err := read(i.Args)
			if err != nil {
				return nil, err
			}
			result, err := m.instruction(i, vs, depth)
			if err != nil {
				return nil, fmt.Errorf("%s:%s:%d:%d: %w", name, label, i.Span.Start.Line, i.Span.Start.Column, err)
			}
			if len(result) != len(i.Dests) {
				return nil, fmt.Errorf("result arity mismatch for %s", i.Op)
			}
			for j, d := range i.Dests {
				env[d] = result[j]
			}
		}
		if m.remaining <= 0 {
			return nil, fmt.Errorf("instruction budget exceeded")
		}
		m.remaining--
		vs, err := read(b.Terminator.Args)
		if err != nil {
			return nil, err
		}
		switch b.Terminator.Op {
		case "return":
			return vs, nil
		case "jump":
			label = b.Terminator.Targets[0]
		case "branch":
			if vs[0].Kind != "bool" {
				return nil, fmt.Errorf("branch needs bool")
			}
			if vs[0].Boolean {
				label = b.Terminator.Targets[0]
			} else {
				label = b.Terminator.Targets[1]
			}
		default:
			return nil, fmt.Errorf("invalid terminator %q", b.Terminator.Op)
		}
	}
}

func (m *machine) instruction(i Instruction, vs []Value, depth int) ([]Value, error) {
	one := func(v Value) ([]Value, error) { return []Value{v}, nil }
	switch i.Op {
	case "move":
		return one(vs[0])
	case "unary", "binary":
		args := []Operand{}
		for _, v := range vs {
			args = append(args, scalar(v))
		}
		if value, ok := fold(i.Operator, args); ok {
			v, err := constant(value)
			return []Value{v}, err
		}
		if i.Operator == "/" {
			return nil, fmt.Errorf("division by zero")
		}
		return nil, fmt.Errorf("invalid operands for %q", i.Operator)
	case "call":
		return m.call(i.Callee, vs, depth+1)
	case "index", "update":
		if vs[0].Kind != "array" || vs[1].Kind != "int" {
			return nil, fmt.Errorf("invalid array operands")
		}
		index, ok := new(big.Int).SetString(vs[1].Integer, 10)
		if !ok || !index.IsInt64() || index.Sign() < 0 || index.Int64() >= int64(len(vs[0].Array)) {
			return nil, fmt.Errorf("array index out of bounds")
		}
		if i.Op == "index" {
			return one(Value{Kind: "int", Integer: vs[0].Array[index.Int64()]})
		}
		a := append([]string{}, vs[0].Array...)
		a[index.Int64()] = vs[2].Integer
		return one(Value{Kind: "array", Array: a})
	case "assert", "assume":
		if !vs[0].Boolean {
			return nil, fmt.Errorf("%s failed", i.Op)
		}
		return []Value{}, nil
	default:
		return nil, fmt.Errorf("unknown instruction %q", i.Op)
	}
}
