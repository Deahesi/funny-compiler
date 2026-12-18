package jvm

import (
	"fmt"

	"compiler/internal/ir"
)

// generatePOJO emits the result carrier class for a function with multiple
// results including at least one int[] (POJO ABI bonus).
func generatePOJO(f *ir.Function, abi funcABI) []byte {
	cls := NewClass(abi.pojoName)
	for i, result := range f.Results {
		cls.AddField(fmt.Sprintf("r%d", i), typeDesc(result), accPublic|accFinal)
	}
	a := cls.newAsm()
	a.load(0, true)
	a.invokespecial("java/lang/Object", "<init>", "()V")
	for i, result := range f.Results {
		a.load(0, true)
		a.load(1+i, result.Kind == "array")
		a.putfield(abi.pojoName, fmt.Sprintf("r%d", i), typeDesc(result))
	}
	a.code.op(0xb1) // return
	code, _ := a.done()
	cls.AddMethod("<init>", abi.ctorDesc, accPublic, code, 2, uint16(1+len(f.Results)))
	return cls.Bytes()
}
