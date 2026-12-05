// Package ir provides typed, non-SSA three-address code for the Funny backend.
package ir

import (
	"compiler/internal/ast"
	"compiler/internal/source"
	"encoding/json"
	"sort"
)

// Operand is either a storage name (ref) or a decimal integer/boolean constant.
type Operand struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

func Ref(name string) Operand  { return Operand{Kind: "ref", Value: name} }
func Int(value string) Operand { return Operand{Kind: "int", Value: value} }
func Bool(value bool) Operand {
	if value {
		return Operand{Kind: "bool", Value: "true"}
	}
	return Operand{Kind: "bool", Value: "false"}
}

type Instruction struct {
	Op       string      `json:"op"`
	Dests    []string    `json:"dests,omitempty"`
	Args     []Operand   `json:"args,omitempty"`
	Operator string      `json:"operator,omitempty"`
	Callee   string      `json:"callee,omitempty"`
	Span     source.Span `json:"span"`
}

// A block has exactly one terminator: jump, branch, or return.
type Terminator struct {
	Op      string    `json:"op"`
	Args    []Operand `json:"args,omitempty"`
	Targets []string  `json:"targets,omitempty"`
}

type Block struct {
	Label        string        `json:"label"`
	Instructions []Instruction `json:"instructions"`
	Terminator   Terminator    `json:"terminator"`
}

// Contracts remain specification metadata; they are not executable checks.
type Contract struct {
	Kind       string          `json:"kind"`
	Block      string          `json:"block"`
	Expression json.RawMessage `json:"expression"`
}

type Function struct {
	Name       string              `json:"name"`
	Parameters []string            `json:"parameters"`
	Results    []ast.Type          `json:"results"`
	Types      map[string]ast.Type `json:"types"`
	Blocks     []*Block            `json:"blocks"`
	Contracts  []Contract          `json:"contracts,omitempty"`
}

type Program struct {
	Functions []*Function `json:"functions"`
}

type CFG struct {
	Successors   map[string][]string `json:"successors"`
	Predecessors map[string][]string `json:"predecessors"`
}

func BuildCFG(f *Function) CFG {
	g := CFG{Successors: map[string][]string{}, Predecessors: map[string][]string{}}
	for _, b := range f.Blocks {
		g.Successors[b.Label] = []string{}
		g.Predecessors[b.Label] = []string{}
	}
	for _, b := range f.Blocks {
		for _, target := range b.Terminator.Targets {
			if !contains(g.Successors[b.Label], target) {
				g.Successors[b.Label] = append(g.Successors[b.Label], target)
				g.Predecessors[target] = append(g.Predecessors[target], b.Label)
			}
		}
	}
	return g
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

type nameSet map[string]bool

func (s nameSet) copy() nameSet {
	out := nameSet{}
	for v := range s {
		out[v] = true
	}
	return out
}
func (s nameSet) addArgs(args []Operand) {
	for _, a := range args {
		if a.Kind == "ref" {
			s[a.Value] = true
		}
	}
}
func sorted(s nameSet) []string {
	out := make([]string, 0, len(s))
	for v := range s {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// Clone copies mutable IR storage. Contract AST metadata is read-only.
func Clone(p *Program) *Program {
	out := &Program{Functions: []*Function{}}
	for _, f := range p.Functions {
		n := *f
		n.Parameters = append([]string{}, f.Parameters...)
		n.Results = append([]ast.Type{}, f.Results...)
		n.Types = map[string]ast.Type{}
		for k, v := range f.Types {
			n.Types[k] = v
		}
		n.Contracts = append([]Contract{}, f.Contracts...)
		n.Blocks = []*Block{}
		for _, b := range f.Blocks {
			c := *b
			c.Instructions = make([]Instruction, len(b.Instructions))
			for i, ins := range b.Instructions {
				c.Instructions[i] = ins
				c.Instructions[i].Args = append([]Operand{}, ins.Args...)
				c.Instructions[i].Dests = append([]string{}, ins.Dests...)
			}
			c.Terminator.Args = append([]Operand{}, b.Terminator.Args...)
			c.Terminator.Targets = append([]string{}, b.Terminator.Targets...)
			n.Blocks = append(n.Blocks, &c)
		}
		out.Functions = append(out.Functions, &n)
	}
	return out
}
