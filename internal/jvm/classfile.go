// Package jvm generates JVM class files (version 49.0) for Funny programs.
package jvm

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const (
	accPublic    = 0x0001
	accPrivate   = 0x0002
	accStatic    = 0x0008
	accFinal     = 0x0010
	accSuper     = 0x0020
	classVersion = 49 // Java 5: StackMapTable is not required.

	typeInt = 10 // newarray element type for int
)

type cpEntry struct {
	tag  byte
	data []byte
}

type constantPool struct {
	entries []cpEntry
	index   map[string]uint16
}

func newConstantPool() *constantPool {
	return &constantPool{index: map[string]uint16{}}
}

func (p *constantPool) add(key string, tag byte, data []byte) uint16 {
	if idx, ok := p.index[key]; ok {
		return idx
	}
	p.entries = append(p.entries, cpEntry{tag: tag, data: data})
	idx := uint16(len(p.entries))
	p.index[key] = idx
	return idx
}

func (p *constantPool) Utf8(s string) uint16 {
	data := make([]byte, 2+len(s))
	binary.BigEndian.PutUint16(data, uint16(len(s)))
	copy(data[2:], s)
	return p.add("U:"+s, 1, data)
}

func (p *constantPool) Integer(v int32) uint16 {
	data := make([]byte, 4)
	binary.BigEndian.PutUint32(data, uint32(v))
	return p.add(fmt.Sprintf("I:%d", v), 3, data)
}

func (p *constantPool) Class(name string) uint16 {
	if idx, ok := p.index["C:"+name]; ok {
		return idx
	}
	nameIndex := p.Utf8(name)
	data := make([]byte, 2)
	binary.BigEndian.PutUint16(data, nameIndex)
	return p.add("C:"+name, 7, data)
}

func (p *constantPool) String(s string) uint16 {
	utf8Index := p.Utf8(s)
	data := make([]byte, 2)
	binary.BigEndian.PutUint16(data, utf8Index)
	return p.add("S:"+s, 8, data)
}

func (p *constantPool) NameAndType(name, desc string) uint16 {
	key := "N:" + name + ":" + desc
	if idx, ok := p.index[key]; ok {
		return idx
	}
	nameIndex := p.Utf8(name)
	descIndex := p.Utf8(desc)
	data := make([]byte, 4)
	binary.BigEndian.PutUint16(data, nameIndex)
	binary.BigEndian.PutUint16(data[2:], descIndex)
	return p.add(key, 12, data)
}

func (p *constantPool) Member(tag byte, prefix, class, name, desc string) uint16 {
	key := prefix + class + "." + name + ":" + desc
	if idx, ok := p.index[key]; ok {
		return idx
	}
	classIndex := p.Class(class)
	natIndex := p.NameAndType(name, desc)
	data := make([]byte, 4)
	binary.BigEndian.PutUint16(data, classIndex)
	binary.BigEndian.PutUint16(data[2:], natIndex)
	return p.add(key, tag, data)
}

func (p *constantPool) Fieldref(class, name, desc string) uint16 {
	return p.Member(9, "F:", class, name, desc)
}

func (p *constantPool) Methodref(class, name, desc string) uint16 {
	return p.Member(10, "M:", class, name, desc)
}

type classField struct {
	access     uint16
	name       uint16
	descriptor uint16
}

type classMethod struct {
	access     uint16
	name       uint16
	descriptor uint16
	code       []byte
	maxStack   uint16
	maxLocals  uint16
}

// Class is a class-file builder. Its constant pool is deduplicated and all
// emitted classes use class-file version 49.0 (Java 5).
type Class struct {
	Name   string
	Access uint16
	pool   *constantPool
	this   uint16
	super  uint16
	fields []classField
	meths  []classMethod
}

func NewClass(name string) *Class {
	pool := newConstantPool()
	c := &Class{Name: name, Access: accPublic | accFinal | accSuper, pool: pool}
	c.this = pool.Class(name)
	c.super = pool.Class("java/lang/Object")
	return c
}

func (c *Class) AddField(name, desc string, access uint16) {
	c.fields = append(c.fields, classField{
		access:     access,
		name:       c.pool.Utf8(name),
		descriptor: c.pool.Utf8(desc),
	})
}

func (c *Class) AddMethod(name, desc string, access uint16, code []byte, maxStack, maxLocals uint16) {
	c.pool.Utf8("Code")
	c.meths = append(c.meths, classMethod{
		access:     access,
		name:       c.pool.Utf8(name),
		descriptor: c.pool.Utf8(desc),
		code:       append([]byte(nil), code...),
		maxStack:   maxStack,
		maxLocals:  maxLocals,
	})
}

func (c *Class) Bytes() []byte {
	var out bytes.Buffer
	writeU2 := func(v uint16) {
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], v)
		out.Write(b[:])
	}
	writeU4 := func(v uint32) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], v)
		out.Write(b[:])
	}
	var codeName uint16
	if len(c.meths) > 0 {
		codeName = c.pool.Utf8("Code")
	}
	out.Write([]byte{0xca, 0xfe, 0xba, 0xbe})
	writeU2(0)
	writeU2(classVersion)
	writeU2(uint16(len(c.pool.entries) + 1))
	for i := range c.pool.entries {
		entry := c.pool.entries[i]
		out.WriteByte(entry.tag)
		out.Write(entry.data)
	}
	writeU2(c.Access)
	writeU2(c.this)
	writeU2(c.super)
	writeU2(0) // interfaces
	writeU2(uint16(len(c.fields)))
	for _, field := range c.fields {
		writeU2(field.access)
		writeU2(field.name)
		writeU2(field.descriptor)
		writeU2(0) // field attributes
	}
	writeU2(uint16(len(c.meths)))
	for _, method := range c.meths {
		writeU2(method.access)
		writeU2(method.name)
		writeU2(method.descriptor)
		writeU2(1) // one Code attribute
		writeU2(codeName)
		writeU4(uint32(12 + len(method.code)))
		writeU2(method.maxStack)
		writeU2(method.maxLocals)
		writeU4(uint32(len(method.code)))
		out.Write(method.code)
		writeU2(0) // exception table
		writeU2(0) // code attributes
	}
	writeU2(0) // class attributes
	return out.Bytes()
}

type branchFixup struct {
	opPos int
	label string
}

type codeBuilder struct {
	buf    []byte
	labels map[string]int
	fixups []branchFixup
}

func newCodeBuilder() *codeBuilder {
	return &codeBuilder{labels: map[string]int{}}
}

func (b *codeBuilder) mark(label string) {
	b.labels[label] = len(b.buf)
}

func (b *codeBuilder) op(op byte) {
	b.buf = append(b.buf, op)
}

func (b *codeBuilder) u1(v byte) {
	b.buf = append(b.buf, v)
}

func (b *codeBuilder) u2(v uint16) {
	b.buf = append(b.buf, byte(v>>8), byte(v))
}

func (b *codeBuilder) branch(op byte, label string) {
	b.fixups = append(b.fixups, branchFixup{opPos: len(b.buf), label: label})
	b.buf = append(b.buf, op, 0, 0)
}

func (b *codeBuilder) bytes() ([]byte, error) {
	out := append([]byte(nil), b.buf...)
	for _, fixup := range b.fixups {
		target, ok := b.labels[fixup.label]
		if !ok {
			return nil, fmt.Errorf("jvm: undefined branch label %q", fixup.label)
		}
		offset := target - fixup.opPos
		if offset < -32768 || offset > 32767 {
			return nil, fmt.Errorf("jvm: branch to %q is out of 16-bit range", fixup.label)
		}
		binary.BigEndian.PutUint16(out[fixup.opPos+1:], uint16(int16(offset)))
	}
	return out, nil
}

// asm is a small bytecode assembler bound to a Class's constant pool.
type asm struct {
	class *Class
	code  *codeBuilder
}

func (c *Class) newAsm() *asm { return &asm{class: c, code: newCodeBuilder()} }

func (a *asm) pushInt(v int32) {
	switch {
	case v >= -1 && v <= 5:
		a.code.op(byte(0x03 + v)) // iconst_0 .. iconst_5, with iconst_m1 = 0x02
	case v >= -128 && v <= 127:
		a.code.op(0x10) // bipush
		a.code.u1(byte(int8(v)))
	case v >= -32768 && v <= 32767:
		a.code.op(0x11) // sipush
		a.code.u2(uint16(int16(v)))
	default:
		a.ldcIndex(a.class.pool.Integer(v))
	}
}

func (a *asm) pushString(s string) {
	a.ldcIndex(a.class.pool.String(s))
}

func (a *asm) ldcIndex(idx uint16) {
	if idx <= 0xff {
		a.code.op(0x12) // ldc
		a.code.u1(byte(idx))
	} else {
		a.code.op(0x13) // ldc_w
		a.code.u2(idx)
	}
}

func (a *asm) load(slot int, ref bool) {
	op := byte(0x15) // iload
	if ref {
		op = 0x19 // aload
	}
	if slot <= 0xff {
		a.code.op(op)
		a.code.u1(byte(slot))
	} else {
		a.code.op(0xc4) // wide
		a.code.op(op)
		a.code.u2(uint16(slot))
	}
}

func (a *asm) store(slot int, ref bool) {
	op := byte(0x36) // istore
	if ref {
		op = 0x3a // astore
	}
	if slot <= 0xff {
		a.code.op(op)
		a.code.u1(byte(slot))
	} else {
		a.code.op(0xc4) // wide
		a.code.op(op)
		a.code.u2(uint16(slot))
	}
}

func (a *asm) invoke(op byte, owner, name, desc string) {
	a.code.op(op)
	a.code.u2(a.class.pool.Methodref(owner, name, desc))
}

func (a *asm) invokestatic(owner, name, desc string) {
	a.invoke(0xb8, owner, name, desc)
}

func (a *asm) invokevirtual(owner, name, desc string) {
	a.invoke(0xb6, owner, name, desc)
}

func (a *asm) invokespecial(owner, name, desc string) {
	a.invoke(0xb7, owner, name, desc)
}

func (a *asm) getstatic(owner, name, desc string) {
	a.code.op(0xb2)
	a.code.u2(a.class.pool.Fieldref(owner, name, desc))
}

func (a *asm) getfield(owner, name, desc string) {
	a.code.op(0xb4)
	a.code.u2(a.class.pool.Fieldref(owner, name, desc))
}

func (a *asm) putfield(owner, name, desc string) {
	a.code.op(0xb5)
	a.code.u2(a.class.pool.Fieldref(owner, name, desc))
}

func (a *asm) newObject(owner string) {
	a.code.op(0xbb)
	a.code.u2(a.class.pool.Class(owner))
}

func (a *asm) done() ([]byte, error) { return a.code.bytes() }
