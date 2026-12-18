package jvm

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"compiler/internal/ast"
	"compiler/internal/ir"
	"compiler/internal/source"
)

const (
	arrayClass = "ImmutableIntArray"
	arrayDesc  = "LImmutableIntArray;"
	mainClass  = "Main"
)

// Options controls JVM class generation.
type Options struct {
	Class          string
	Entry          string
	Args           []string
	RuntimeAsserts bool
}

type resultKind string

const (
	resultVoid         resultKind = "void"
	resultSingleScalar resultKind = "single-scalar"
	resultSingleArray  resultKind = "single-array"
	resultTupleArray   resultKind = "tuple-array"
	resultPOJO         resultKind = "pojo"
)

type funcABI struct {
	name       string
	params     []ast.Type
	results    []ast.Type
	paramDescs []string
	returnDesc string
	resultKind resultKind
	pojoName   string
	methodDesc string
	ctorDesc   string
}

func typeDesc(t ast.Type) string {
	switch t.Kind {
	case "int":
		return "I"
	case "bool":
		return "Z"
	case "array":
		return arrayDesc
	default:
		return "I"
	}
}

func buildABI(f *ir.Function) (funcABI, error) {
	abi := funcABI{name: f.Name, results: append([]ast.Type{}, f.Results...)}
	for _, p := range f.Parameters {
		t, ok := f.Types[p]
		if !ok {
			return abi, fmt.Errorf("function %q: missing type for parameter %q", f.Name, p)
		}
		abi.params = append(abi.params, t)
		abi.paramDescs = append(abi.paramDescs, typeDesc(t))
	}
	for _, r := range f.Results {
		if r.Kind != "int" && r.Kind != "bool" && r.Kind != "array" {
			return abi, fmt.Errorf("function %q: unsupported result type %s", f.Name, r)
		}
	}
	switch len(f.Results) {
	case 0:
		abi.resultKind, abi.returnDesc = resultVoid, "V"
	case 1:
		if f.Results[0].Kind == "array" {
			abi.resultKind, abi.returnDesc = resultSingleArray, arrayDesc
		} else {
			abi.resultKind, abi.returnDesc = resultSingleScalar, typeDesc(f.Results[0])
		}
	default:
		hasArray := false
		fieldDescs := make([]string, len(f.Results))
		for i, r := range f.Results {
			if r.Kind == "array" {
				hasArray = true
			}
			fieldDescs[i] = typeDesc(r)
		}
		if hasArray {
			abi.resultKind = resultPOJO
			abi.pojoName = f.Name + "Result"
			abi.returnDesc = "L" + abi.pojoName + ";"
			abi.ctorDesc = "(" + strings.Join(fieldDescs, "") + ")V"
		} else {
			abi.resultKind = resultTupleArray
			abi.returnDesc = "[I"
		}
	}
	abi.methodDesc = "(" + strings.Join(abi.paramDescs, "") + ")" + abi.returnDesc
	return abi, nil
}

type entryArg struct {
	typ     ast.Type
	intVal  int32
	boolVal bool
}

func parseEntryArgs(f *ir.Function, raw []string) ([]entryArg, error) {
	for i, p := range f.Parameters {
		t := f.Types[p]
		if t.Kind == "array" {
			return nil, fmt.Errorf("entry function %q parameter %d (%s) is an array: arrays are not supported as entry arguments", f.Name, i+1, p)
		}
	}
	if len(raw) != len(f.Parameters) {
		return nil, fmt.Errorf("entry function %q expects %d argument(s), got %d", f.Name, len(f.Parameters), len(raw))
	}
	args := make([]entryArg, len(raw))
	for i, text := range raw {
		t := f.Types[f.Parameters[i]]
		text = strings.TrimSpace(text)
		arg := entryArg{typ: t}
		switch t.Kind {
		case "int":
			v, err := strconv.ParseInt(text, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("entry argument %d: invalid int %q", i+1, text)
			}
			arg.intVal = int32(v)
		case "bool":
			switch text {
			case "true":
				arg.boolVal = true
			case "false":
				arg.boolVal = false
			default:
				return nil, fmt.Errorf("entry argument %d: expected bool (true/false), got %q", i+1, text)
			}
		default:
			return nil, fmt.Errorf("entry argument %d: unsupported type %s", i+1, t)
		}
		args[i] = arg
	}
	return args, nil
}

func validClassIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
		digit := c >= '0' && c <= '9'
		if i == 0 && !letter {
			return false
		}
		if i > 0 && !letter && !digit {
			return false
		}
	}
	return true
}

// Generate lowers an IR program to a module class, optional POJO result
// classes, and the Main entry-point class. Keys in the returned map are file
// names such as "Module.class".
func Generate(p *ir.Program, opts Options) (map[string][]byte, []source.Diagnostic) {
	fail := func(format string, args ...any) (map[string][]byte, []source.Diagnostic) {
		return nil, []source.Diagnostic{{Message: fmt.Sprintf(format, args...)}}
	}
	if p == nil {
		return fail("jvm: no program")
	}
	if opts.Class == "" {
		opts.Class = "Module"
	}
	if !validClassIdentifier(opts.Class) {
		return fail("jvm: invalid class name %q", opts.Class)
	}
	if opts.Class == mainClass || opts.Class == arrayClass {
		return fail("jvm: class name %q conflicts with generated class %q", opts.Class, opts.Class)
	}

	abiByFunc := map[string]funcABI{}
	for _, f := range p.Functions {
		abi, err := buildABI(f)
		if err != nil {
			return fail("%v", err)
		}
		abiByFunc[f.Name] = abi
	}
	// Check generated class names before emitting anything.
	usedClasses := map[string]string{mainClass: "Main", arrayClass: arrayClass, opts.Class: "module class"}
	for _, f := range p.Functions {
		abi := abiByFunc[f.Name]
		if abi.resultKind != resultPOJO {
			continue
		}
		if previous, ok := usedClasses[abi.pojoName]; ok {
			return fail("jvm: result class %q for function %q conflicts with %s", abi.pojoName, f.Name, previous)
		}
		usedClasses[abi.pojoName] = "result class of " + f.Name
	}

	functions := map[string]*ir.Function{}
	for _, f := range p.Functions {
		functions[f.Name] = f
	}
	entryName := opts.Entry
	if entryName == "" {
		entryName = "main"
	}
	entry := functions[entryName]
	if entry == nil {
		names := make([]string, 0, len(p.Functions))
		for _, f := range p.Functions {
			names = append(names, f.Name)
		}
		sort.Strings(names)
		return fail("jvm: entry function %q not found (available: %s)", entryName, strings.Join(names, ", "))
	}
	parsedArgs, err := parseEntryArgs(entry, opts.Args)
	if err != nil {
		return fail("jvm: %v", err)
	}

	module := NewClass(opts.Class)
	for _, f := range p.Functions {
		abi := abiByFunc[f.Name]
		code, maxStack, maxLocals, err := generateFunction(module, opts.Class, f, abi, abiByFunc, opts.RuntimeAsserts)
		if err != nil {
			return fail("jvm: function %q: %v", f.Name, err)
		}
		module.AddMethod(f.Name, abi.methodDesc, accPublic|accStatic, code, maxStack, maxLocals)
	}

	files := map[string][]byte{opts.Class + ".class": module.Bytes()}
	for _, f := range p.Functions {
		abi := abiByFunc[f.Name]
		if abi.resultKind == resultPOJO {
			files[abi.pojoName+".class"] = generatePOJO(f, abi)
		}
	}
	mainBytes, err := generateMain(opts.Class, abiByFunc[entryName], parsedArgs)
	if err != nil {
		return fail("jvm: Main: %v", err)
	}
	files[mainClass+".class"] = mainBytes
	return files, nil
}

type functionGenerator struct {
	module         string
	f              *ir.Function
	abi            funcABI
	gen            *asm
	slots          map[string]int
	maxLocals      int
	funcs          map[string]funcABI
	runtimeAsserts bool
	labelCounter   int
}

func generateFunction(class *Class, module string, f *ir.Function, abi funcABI, funcs map[string]funcABI, runtimeAsserts bool) ([]byte, uint16, uint16, error) {
	slots := map[string]int{}
	next := 0
	paramSet := map[string]bool{}
	for _, name := range f.Parameters {
		if _, ok := f.Types[name]; !ok {
			return nil, 0, 0, fmt.Errorf("missing type for parameter %q", name)
		}
		slots[name] = next
		next++
		paramSet[name] = true
	}
	rest := make([]string, 0, len(f.Types))
	for name := range f.Types {
		if _, ok := slots[name]; !ok {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		slots[name] = next
		next++
	}
	if next > 65535 {
		return nil, 0, 0, fmt.Errorf("too many local variables")
	}
	gen := &functionGenerator{
		module: module, f: f, abi: abi, gen: class.newAsm(),
		slots: slots, maxLocals: next, funcs: funcs, runtimeAsserts: runtimeAsserts,
	}
	// All int[] locals and results start as immutable empty arrays. Parameters
	// receive their values from the caller and are not overwritten.
	for _, name := range rest {
		t := f.Types[name]
		if t.Kind != "array" {
			continue
		}
		gen.gen.pushInt(0)
		gen.gen.code.op(0xbc) // newarray
		gen.gen.code.u1(typeInt)
		gen.gen.invokestatic(arrayClass, "of", "([I)"+arrayDesc)
		gen.gen.store(slots[name], true)
	}
	if len(f.Blocks) == 0 {
		return nil, 0, 0, fmt.Errorf("no basic blocks")
	}
	for _, b := range f.Blocks {
		gen.gen.code.mark(b.Label)
		for _, ins := range b.Instructions {
			if err := gen.emitInstruction(ins); err != nil {
				return nil, 0, 0, err
			}
		}
		if err := gen.emitTerminator(b.Terminator); err != nil {
			return nil, 0, 0, err
		}
	}
	code, err := gen.gen.done()
	if err != nil {
		return nil, 0, 0, err
	}
	maxArgs := 0
	for _, b := range f.Blocks {
		if len(b.Instructions) > 0 {
			for _, ins := range b.Instructions {
				if len(ins.Args) > maxArgs {
					maxArgs = len(ins.Args)
				}
			}
		}
		if len(b.Terminator.Args) > maxArgs {
			maxArgs = len(b.Terminator.Args)
		}
	}
	maxStack := 16 + 2*maxArgs
	if maxStack > 65535 {
		return nil, 0, 0, fmt.Errorf("stack requirement too large")
	}
	return code, uint16(maxStack), uint16(next), nil
}

func (g *functionGenerator) nextLabel(prefix string) string {
	g.labelCounter++
	return fmt.Sprintf("%s%d", prefix, g.labelCounter)
}

func (g *functionGenerator) slot(name string) (int, ast.Type, bool) {
	slot, ok := g.slots[name]
	if !ok {
		return 0, ast.Type{}, false
	}
	return slot, g.f.Types[name], true
}

func (g *functionGenerator) loadOperand(o ir.Operand, expected ast.Type) error {
	switch o.Kind {
	case "ref":
		slot, t, ok := g.slot(o.Value)
		if !ok {
			return fmt.Errorf("unknown storage %q", o.Value)
		}
		g.gen.load(slot, t.Kind == "array")
		return nil
	case "int":
		v, err := strconv.ParseInt(o.Value, 10, 32)
		if err != nil {
			return fmt.Errorf("invalid integer literal %q", o.Value)
		}
		g.gen.pushInt(int32(v))
		return nil
	case "bool":
		switch o.Value {
		case "true":
			g.gen.pushInt(1)
		case "false":
			g.gen.pushInt(0)
		default:
			return fmt.Errorf("invalid boolean literal %q", o.Value)
		}
		return nil
	default:
		return fmt.Errorf("invalid operand kind %q", o.Kind)
	}
}

func (g *functionGenerator) storeDest(name string) error {
	slot, t, ok := g.slot(name)
	if !ok {
		return fmt.Errorf("unknown destination %q", name)
	}
	g.gen.store(slot, t.Kind == "array")
	return nil
}

func (g *functionGenerator) emitInstruction(i ir.Instruction) error {
	switch i.Op {
	case "move":
		if len(i.Dests) != 1 || len(i.Args) != 1 {
			return fmt.Errorf("move requires one destination and one argument")
		}
		_, destType, ok := g.slot(i.Dests[0])
		if !ok {
			return fmt.Errorf("unknown destination %q", i.Dests[0])
		}
		if err := g.loadOperand(i.Args[0], destType); err != nil {
			return err
		}
		return g.storeDest(i.Dests[0])
	case "unary":
		if len(i.Dests) != 1 || len(i.Args) != 1 {
			return fmt.Errorf("unary requires one destination and one argument")
		}
		if err := g.loadOperand(i.Args[0], ast.IntType); err != nil {
			return err
		}
		switch i.Operator {
		case "-":
			g.gen.code.op(0x74) // ineg
		case "not":
			g.gen.pushInt(1)
			g.gen.code.op(0x82) // ixor
		default:
			return fmt.Errorf("unsupported unary operator %q", i.Operator)
		}
		return g.storeDest(i.Dests[0])
	case "binary":
		return g.emitBinary(i)
	case "call":
		return g.emitCall(i)
	case "length":
		if len(i.Dests) != 1 || len(i.Args) != 1 {
			return fmt.Errorf("length requires one destination and one argument")
		}
		if err := g.loadOperand(i.Args[0], ast.IntArrayType); err != nil {
			return err
		}
		g.gen.invokevirtual(arrayClass, "length", "()I")
		return g.storeDest(i.Dests[0])
	case "index":
		if len(i.Dests) != 1 || len(i.Args) != 2 {
			return fmt.Errorf("index requires one destination and two arguments")
		}
		if err := g.loadOperand(i.Args[0], ast.IntArrayType); err != nil {
			return err
		}
		if err := g.loadOperand(i.Args[1], ast.IntType); err != nil {
			return err
		}
		g.gen.invokevirtual(arrayClass, "get", "(I)I")
		return g.storeDest(i.Dests[0])
	case "update":
		if len(i.Dests) != 1 || len(i.Args) != 3 {
			return fmt.Errorf("update requires one destination and three arguments")
		}
		if err := g.loadOperand(i.Args[0], ast.IntArrayType); err != nil {
			return err
		}
		if err := g.loadOperand(i.Args[1], ast.IntType); err != nil {
			return err
		}
		if err := g.loadOperand(i.Args[2], ast.IntType); err != nil {
			return err
		}
		g.gen.invokevirtual(arrayClass, "with", "(II)"+arrayDesc)
		return g.storeDest(i.Dests[0])
	case "assert", "assume":
		if len(i.Args) != 1 {
			return fmt.Errorf("%s requires one argument", i.Op)
		}
		if err := g.loadOperand(i.Args[0], ast.BoolType); err != nil {
			return err
		}
		if !g.runtimeAsserts {
			g.gen.code.op(0x57) // pop; predicate is still evaluated
			return nil
		}
		okLabel := g.nextLabel("check_ok")
		g.gen.code.branch(0x9a, okLabel) // ifne
		g.gen.newObject("java/lang/AssertionError")
		g.gen.code.op(0x59) // dup
		g.gen.invokespecial("java/lang/AssertionError", "<init>", "()V")
		g.gen.code.op(0xbf) // athrow
		g.gen.code.mark(okLabel)
		return nil
	default:
		return fmt.Errorf("unsupported instruction %q", i.Op)
	}
}

func (g *functionGenerator) emitBinary(i ir.Instruction) error {
	if len(i.Dests) != 1 || len(i.Args) != 2 {
		return fmt.Errorf("binary requires one destination and two arguments")
	}
	if err := g.loadOperand(i.Args[0], ast.IntType); err != nil {
		return err
	}
	if err := g.loadOperand(i.Args[1], ast.IntType); err != nil {
		return err
	}
	compareOpcodes := map[string]byte{
		"==": 0x9f, "!=": 0xa0, "<": 0xa1, ">=": 0xa2, ">": 0xa3, "<=": 0xa4,
	}
	if op, ok := compareOpcodes[i.Operator]; ok {
		trueLabel, endLabel := g.nextLabel("cmp_true"), g.nextLabel("cmp_end")
		g.gen.code.branch(op, trueLabel)
		g.gen.pushInt(0)
		g.gen.code.branch(0xa7, endLabel) // goto
		g.gen.code.mark(trueLabel)
		g.gen.pushInt(1)
		g.gen.code.mark(endLabel)
		return g.storeDest(i.Dests[0])
	}
	var op byte
	switch i.Operator {
	case "+":
		op = 0x60
	case "-":
		op = 0x64
	case "*":
		op = 0x68
	case "/":
		op = 0x6c
	case "and":
		op = 0x7e // iand (non-short-circuit fallback)
	case "or":
		op = 0x80 // ior
	default:
		return fmt.Errorf("unsupported binary operator %q", i.Operator)
	}
	g.gen.code.op(op)
	return g.storeDest(i.Dests[0])
}

func (g *functionGenerator) emitCall(i ir.Instruction) error {
	callee, ok := g.funcs[i.Callee]
	if !ok {
		return fmt.Errorf("unknown callee %q", i.Callee)
	}
	if len(i.Args) != len(callee.paramDescs) {
		return fmt.Errorf("call to %q expects %d argument(s), got %d", i.Callee, len(callee.paramDescs), len(i.Args))
	}
	for idx, arg := range i.Args {
		if err := g.loadOperand(arg, callee.params[idx]); err != nil {
			return err
		}
	}
	g.gen.invokestatic(g.module, i.Callee, callee.methodDesc)
	switch callee.resultKind {
	case resultVoid:
		if len(i.Dests) != 0 {
			return fmt.Errorf("void call to %q has destinations", i.Callee)
		}
		return nil
	case resultSingleScalar, resultSingleArray:
		if len(i.Dests) != 1 {
			return fmt.Errorf("call to %q expects one destination, got %d", i.Callee, len(i.Dests))
		}
		return g.storeDest(i.Dests[0])
	case resultTupleArray:
		if len(i.Dests) != len(callee.results) {
			return fmt.Errorf("call to %q expects %d destinations, got %d", i.Callee, len(callee.results), len(i.Dests))
		}
		for idx, dest := range i.Dests {
			g.gen.code.op(0x59) // dup
			g.gen.pushInt(int32(idx))
			g.gen.code.op(0x2e) // iaload
			if err := g.storeDest(dest); err != nil {
				return err
			}
		}
		g.gen.code.op(0x57) // pop array reference
		return nil
	case resultPOJO:
		if len(i.Dests) != len(callee.results) {
			return fmt.Errorf("call to %q expects %d destinations, got %d", i.Callee, len(callee.results), len(i.Dests))
		}
		for idx, dest := range i.Dests {
			g.gen.code.op(0x59) // dup
			g.gen.getfield(callee.pojoName, fmt.Sprintf("r%d", idx), typeDesc(callee.results[idx]))
			if err := g.storeDest(dest); err != nil {
				return err
			}
		}
		g.gen.code.op(0x57) // pop POJO reference
		return nil
	default:
		return fmt.Errorf("unknown result kind for %q", i.Callee)
	}
}

func (g *functionGenerator) emitTerminator(t ir.Terminator) error {
	switch t.Op {
	case "jump":
		if len(t.Targets) != 1 {
			return fmt.Errorf("jump requires one target")
		}
		g.gen.code.branch(0xa7, t.Targets[0]) // goto
		return nil
	case "branch":
		if len(t.Targets) != 2 || len(t.Args) != 1 {
			return fmt.Errorf("branch requires one condition and two targets")
		}
		if err := g.loadOperand(t.Args[0], ast.BoolType); err != nil {
			return err
		}
		g.gen.code.branch(0x9a, t.Targets[0]) // ifne
		g.gen.code.branch(0xa7, t.Targets[1]) // goto
		return nil
	case "return":
		return g.emitReturn(t)
	default:
		return fmt.Errorf("unsupported terminator %q", t.Op)
	}
}

func (g *functionGenerator) emitReturn(t ir.Terminator) error {
	if len(t.Args) != len(g.abi.results) {
		return fmt.Errorf("return expects %d value(s), got %d", len(g.abi.results), len(t.Args))
	}
	switch g.abi.resultKind {
	case resultVoid:
		g.gen.code.op(0xb1) // return
	case resultSingleScalar:
		if err := g.loadOperand(t.Args[0], g.abi.results[0]); err != nil {
			return err
		}
		g.gen.code.op(0xac) // ireturn
	case resultSingleArray:
		if err := g.loadOperand(t.Args[0], g.abi.results[0]); err != nil {
			return err
		}
		g.gen.code.op(0xb0) // areturn
	case resultTupleArray:
		g.gen.pushInt(int32(len(g.abi.results)))
		g.gen.code.op(0xbc) // newarray
		g.gen.code.u1(typeInt)
		for idx, arg := range t.Args {
			g.gen.code.op(0x59) // dup
			g.gen.pushInt(int32(idx))
			if err := g.loadOperand(arg, g.abi.results[idx]); err != nil {
				return err
			}
			g.gen.code.op(0x4f) // iastore
		}
		g.gen.code.op(0xb0) // areturn
	case resultPOJO:
		g.gen.newObject(g.abi.pojoName)
		g.gen.code.op(0x59) // dup
		for idx, arg := range t.Args {
			if err := g.loadOperand(arg, g.abi.results[idx]); err != nil {
				return err
			}
		}
		g.gen.invokespecial(g.abi.pojoName, "<init>", g.abi.ctorDesc)
		g.gen.code.op(0xb0) // areturn
	default:
		return fmt.Errorf("unknown result kind %q", g.abi.resultKind)
	}
	return nil
}
