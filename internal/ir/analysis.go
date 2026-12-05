package ir

import (
	"sort"
	"strings"
)

type Liveness struct {
	In  map[string][]string `json:"in"`
	Out map[string][]string `json:"out"`
}

func Live(f *Function) Liveness {
	use, def, in, out := map[string]nameSet{}, map[string]nameSet{}, map[string]nameSet{}, map[string]nameSet{}
	cfg := BuildCFG(f)
	for _, b := range f.Blocks {
		u, d := nameSet{}, nameSet{}
		read := func(args []Operand) {
			for _, a := range args {
				if a.Kind == "ref" && !d[a.Value] {
					u[a.Value] = true
				}
			}
		}
		for _, i := range b.Instructions {
			read(i.Args)
			for _, v := range i.Dests {
				d[v] = true
			}
		}
		read(b.Terminator.Args)
		use[b.Label], def[b.Label], in[b.Label], out[b.Label] = u, d, nameSet{}, nameSet{}
	}
	for changed := true; changed; {
		changed = false
		for i := len(f.Blocks) - 1; i >= 0; i-- {
			label := f.Blocks[i].Label
			o := nameSet{}
			for _, next := range cfg.Successors[label] {
				for v := range in[next] {
					o[v] = true
				}
			}
			n := use[label].copy()
			for v := range o {
				if !def[label][v] {
					n[v] = true
				}
			}
			if !sameSet(n, in[label]) || !sameSet(o, out[label]) {
				changed = true
			}
			in[label], out[label] = n, o
		}
	}
	result := Liveness{In: map[string][]string{}, Out: map[string][]string{}}
	for label := range in {
		result.In[label], result.Out[label] = sorted(in[label]), sorted(out[label])
	}
	return result
}

func sameSet(a, b nameSet) bool {
	if len(a) != len(b) {
		return false
	}
	for v := range a {
		if !b[v] {
			return false
		}
	}
	return true
}
func names(xs []string) nameSet {
	s := nameSet{}
	for _, x := range xs {
		s[x] = true
	}
	return s
}

type Allocation struct {
	Edges      map[string][]string `json:"edges"`
	Colors     map[string]int      `json:"colors"`
	ColorCount int                 `json:"colorCount"`
}

// Allocate includes locals and parameters as well as temporaries. Colors are
// abstract storage slots; backend-specific register classes are not assumed.
func Allocate(f *Function) Allocation {
	edges := map[string]nameSet{}
	ensure := func(v string) {
		if edges[v] == nil {
			edges[v] = nameSet{}
		}
	}
	connect := func(a, b string) {
		ensure(a)
		ensure(b)
		if a != b {
			edges[a][b], edges[b][a] = true, true
		}
	}
	clique := func(live nameSet) {
		for a := range live {
			ensure(a)
			for b := range live {
				connect(a, b)
			}
		}
	}
	liveness := Live(f)
	for _, p := range f.Parameters {
		ensure(p)
		// Parameters are simultaneous definitions at function entry. Even an
		// unused parameter must not overwrite a live argument in the prologue.
		for _, other := range f.Parameters {
			connect(p, other)
		}
	}
	for _, b := range f.Blocks {
		live := names(liveness.Out[b.Label])
		live.addArgs(b.Terminator.Args)
		clique(live)
		for j := len(b.Instructions) - 1; j >= 0; j-- {
			i := b.Instructions[j]
			for _, d := range i.Dests {
				ensure(d)
				for v := range live {
					connect(d, v)
				}
				for _, other := range i.Dests {
					connect(d, other)
				}
			}
			for _, d := range i.Dests {
				delete(live, d)
			}
			live.addArgs(i.Args)
			clique(live)
		}
	}
	order := make([]string, 0, len(edges))
	for v := range edges {
		order = append(order, v)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if len(edges[a]) != len(edges[b]) {
			return len(edges[a]) > len(edges[b])
		}
		return a < b
	})
	result := Allocation{Edges: map[string][]string{}, Colors: map[string]int{}}
	for _, v := range order {
		used := map[int]bool{}
		for n := range edges[v] {
			if color, ok := result.Colors[n]; ok {
				used[color] = true
			}
		}
		color := 0
		for used[color] {
			color++
		}
		result.Colors[v] = color
		if color+1 > result.ColorCount {
			result.ColorCount = color + 1
		}
		result.Edges[v] = sorted(edges[v])
	}
	return result
}

type Metrics struct {
	Instructions int `json:"instructions"`
	Temporaries  int `json:"temporaries"`
	Blocks       int `json:"blocks"`
	Colors       int `json:"colors"`
}

type Analysis struct {
	Name       string     `json:"name"`
	CFG        CFG        `json:"cfg"`
	Liveness   Liveness   `json:"liveness"`
	Allocation Allocation `json:"allocation"`
	Metrics    Metrics    `json:"metrics"`
}

func Analyze(p *Program) []Analysis {
	out := []Analysis{}
	for _, f := range p.Functions {
		a := Analysis{Name: f.Name, CFG: BuildCFG(f), Liveness: Live(f), Allocation: Allocate(f)}
		temps := nameSet{}
		track := func(v string) {
			if strings.HasPrefix(v, "t") {
				temps[v] = true
			}
		}
		for _, b := range f.Blocks {
			a.Metrics.Instructions += len(b.Instructions) + 1 // includes terminators
			for _, i := range b.Instructions {
				for _, v := range i.Dests {
					track(v)
				}
				for _, x := range i.Args {
					if x.Kind == "ref" {
						track(x.Value)
					}
				}
			}
			for _, x := range b.Terminator.Args {
				if x.Kind == "ref" {
					track(x.Value)
				}
			}
		}
		a.Metrics.Blocks, a.Metrics.Temporaries, a.Metrics.Colors = len(f.Blocks), len(temps), a.Allocation.ColorCount
		out = append(out, a)
	}
	return out
}
