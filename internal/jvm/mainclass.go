package jvm

import (
	"fmt"
	"strings"
)

// generateMain emits Main with a static String[] main method that calls the
// selected entry function and prints its results.
func generateMain(module string, entry funcABI, args []entryArg) ([]byte, error) {
	cls := NewClass(mainClass)
	a := cls.newAsm()

	if len(entry.params) == 0 {
		a.invokestatic(module, entry.name, entry.methodDesc)
	} else {
		a.load(0, true)
		a.code.op(0xbe)                 // arraylength
		a.code.branch(0x99, "embedded") // ifeq: no runtime args, use compile-time defaults
		a.load(0, true)
		a.code.op(0xbe) // arraylength
		a.pushInt(int32(len(entry.params)))
		a.code.branch(0xa2, "parseArgs") // if_icmpge: enough runtime args
		paramTypes := make([]string, len(entry.params))
		for i, param := range entry.params {
			paramTypes[i] = param.Kind
		}
		usage := fmt.Sprintf("Main: entry %s expects %d argument(s): %s; got ", entry.name, len(entry.params), strings.Join(paramTypes, ", "))
		a.getstatic("java/lang/System", "err", "Ljava/io/PrintStream;")
		a.newObject("java/lang/StringBuilder")
		a.code.op(0x59) // dup
		a.invokespecial("java/lang/StringBuilder", "<init>", "()V")
		a.pushString(usage)
		a.invokevirtual("java/lang/StringBuilder", "append", "(Ljava/lang/String;)Ljava/lang/StringBuilder;")
		a.load(0, true)
		a.code.op(0xbe) // arraylength
		a.invokevirtual("java/lang/StringBuilder", "append", "(I)Ljava/lang/StringBuilder;")
		a.invokevirtual("java/lang/StringBuilder", "toString", "()Ljava/lang/String;")
		a.invokevirtual("java/io/PrintStream", "println", "(Ljava/lang/String;)V")
		a.pushInt(2)
		a.invokestatic("java/lang/System", "exit", "(I)V")
		a.code.mark("parseArgs")
		for i, param := range entry.params {
			a.load(0, true)
			a.pushInt(int32(i))
			a.code.op(0x32) // aaload
			switch param.Kind {
			case "int":
				a.invokestatic("java/lang/Integer", "parseInt", "(Ljava/lang/String;)I")
			case "bool":
				a.pushString("true")
				a.invokevirtual("java/lang/String", "equals", "(Ljava/lang/Object;)Z")
			default:
				return nil, fmt.Errorf("unsupported entry parameter type %s", param)
			}
		}
		a.code.branch(0xa7, "call") // goto
		a.code.mark("embedded")
		for _, arg := range args {
			if arg.typ.Kind == "bool" {
				if arg.boolVal {
					a.pushInt(1)
				} else {
					a.pushInt(0)
				}
			} else {
				a.pushInt(arg.intVal)
			}
		}
		a.code.mark("call")
		a.invokestatic(module, entry.name, entry.methodDesc)
	}

	switch entry.resultKind {
	case resultVoid:
	case resultSingleScalar:
		a.store(1, false)
		if entry.results[0].Kind == "bool" {
			a.load(1, false)
			a.invokestatic(mainClass, "__printBool", "(Z)V")
		} else {
			a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
			a.load(1, false)
			a.invokevirtual("java/io/PrintStream", "println", "(I)V")
		}
	case resultSingleArray:
		a.store(1, true)
		a.load(1, true)
		a.invokestatic(mainClass, "__printArray", "("+arrayDesc+")V")
	case resultTupleArray:
		a.store(1, true)
		for i, result := range entry.results {
			if result.Kind == "bool" {
				a.load(1, true)
				a.pushInt(int32(i))
				a.code.op(0x2e) // iaload
				a.invokestatic(mainClass, "__printBool", "(Z)V")
			} else {
				a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
				a.load(1, true)
				a.pushInt(int32(i))
				a.code.op(0x2e) // iaload
				a.invokevirtual("java/io/PrintStream", "println", "(I)V")
			}
		}
	case resultPOJO:
		a.store(1, true)
		for i, result := range entry.results {
			field := fmt.Sprintf("r%d", i)
			switch result.Kind {
			case "array":
				a.load(1, true)
				a.getfield(entry.pojoName, field, typeDesc(result))
				a.invokestatic(mainClass, "__printArray", "("+arrayDesc+")V")
			case "bool":
				a.load(1, true)
				a.getfield(entry.pojoName, field, typeDesc(result))
				a.invokestatic(mainClass, "__printBool", "(Z)V")
			default:
				a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
				a.load(1, true)
				a.getfield(entry.pojoName, field, typeDesc(result))
				a.invokevirtual("java/io/PrintStream", "println", "(I)V")
			}
		}
	default:
		return nil, fmt.Errorf("unsupported result kind %s", entry.resultKind)
	}
	a.code.op(0xb1) // return
	mainCode, err := a.done()
	if err != nil {
		return nil, err
	}
	maxStack := 16 + 2*len(entry.params)
	cls.AddMethod("main", "([Ljava/lang/String;)V", accPublic|accStatic, mainCode, uint16(maxStack), 2)

	boolCode, err := buildPrintBool(cls)
	if err != nil {
		return nil, err
	}
	cls.AddMethod("__printBool", "(Z)V", accPrivate|accStatic, boolCode, 2, 1)

	arrayCode, err := buildPrintArray(cls)
	if err != nil {
		return nil, err
	}
	cls.AddMethod("__printArray", "("+arrayDesc+")V", accPrivate|accStatic, arrayCode, 6, 3)
	return cls.Bytes(), nil
}

func buildPrintBool(cls *Class) ([]byte, error) {
	a := cls.newAsm()
	a.load(0, false)
	a.code.branch(0x99, "false") // ifeq
	a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
	a.pushString("true")
	a.invokevirtual("java/io/PrintStream", "println", "(Ljava/lang/String;)V")
	a.code.op(0xb1) // return
	a.code.mark("false")
	a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
	a.pushString("false")
	a.invokevirtual("java/io/PrintStream", "println", "(Ljava/lang/String;)V")
	a.code.op(0xb1)
	return a.done()
}

func buildPrintArray(cls *Class) ([]byte, error) {
	a := cls.newAsm()
	a.newObject("java/lang/StringBuilder")
	a.code.op(0x59) // dup
	a.invokespecial("java/lang/StringBuilder", "<init>", "()V")
	a.store(2, true)
	a.load(2, true)
	a.pushString("[")
	a.invokevirtual("java/lang/StringBuilder", "append", "(Ljava/lang/String;)Ljava/lang/StringBuilder;")
	a.code.op(0x57) // pop
	a.pushInt(0)
	a.store(1, false)
	a.code.mark("loop")
	a.load(1, false)
	a.load(0, true)
	a.invokevirtual(arrayClass, "length", "()I")
	a.code.branch(0xa2, "end") // if_icmpge
	a.load(1, false)
	a.code.branch(0x9e, "nosep") // ifle
	a.load(2, true)
	a.pushString(", ")
	a.invokevirtual("java/lang/StringBuilder", "append", "(Ljava/lang/String;)Ljava/lang/StringBuilder;")
	a.code.op(0x57)
	a.code.mark("nosep")
	a.load(2, true)
	a.load(0, true)
	a.load(1, false)
	a.invokevirtual(arrayClass, "get", "(I)I")
	a.invokevirtual("java/lang/StringBuilder", "append", "(I)Ljava/lang/StringBuilder;")
	a.code.op(0x57)
	a.load(1, false)
	a.pushInt(1)
	a.code.op(0x60) // iadd
	a.store(1, false)
	a.code.branch(0xa7, "loop") // goto
	a.code.mark("end")
	a.load(2, true)
	a.pushString("]")
	a.invokevirtual("java/lang/StringBuilder", "append", "(Ljava/lang/String;)Ljava/lang/StringBuilder;")
	a.code.op(0x57)
	a.getstatic("java/lang/System", "out", "Ljava/io/PrintStream;")
	a.load(2, true)
	a.invokevirtual("java/lang/StringBuilder", "toString", "()Ljava/lang/String;")
	a.invokevirtual("java/io/PrintStream", "println", "(Ljava/lang/String;)V")
	a.code.op(0xb1)
	return a.done()
}
