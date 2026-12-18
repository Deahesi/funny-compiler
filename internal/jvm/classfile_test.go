package jvm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

type testCPItem struct {
	tag  byte
	utf8 string
	a    uint16
	b    uint16
	u4   uint32
}

type testField struct {
	access     uint16
	name, desc string
}

type testMethod struct {
	access     uint16
	name, desc string
	maxStack   uint16
	maxLocals  uint16
	code       []byte
}

type testClass struct {
	minor, major uint16
	access       uint16
	this, super  uint16
	cp           []testCPItem
	fields       []testField
	methods      []testMethod
}

func parseTestClass(t *testing.T, data []byte) *testClass {
	t.Helper()
	pos := 0
	need := func(n int) {
		if pos+n > len(data) {
			t.Fatalf("truncated class file at %d (need %d, len %d)", pos, n, len(data))
		}
	}
	u1 := func() byte {
		need(1)
		v := data[pos]
		pos++
		return v
	}
	u2 := func() uint16 {
		need(2)
		v := binary.BigEndian.Uint16(data[pos:])
		pos += 2
		return v
	}
	u4 := func() uint32 {
		need(4)
		v := binary.BigEndian.Uint32(data[pos:])
		pos += 4
		return v
	}
	if u4() != 0xcafebabe {
		t.Fatal("bad magic")
	}
	c := &testClass{minor: u2(), major: u2()}
	cpCount := int(u2())
	c.cp = make([]testCPItem, cpCount)
	for i := 1; i < cpCount; i++ {
		tag := u1()
		item := testCPItem{tag: tag}
		switch tag {
		case 1:
			n := int(u2())
			need(n)
			item.utf8 = string(data[pos : pos+n])
			pos += n
		case 3:
			item.u4 = u4()
		case 7, 8:
			item.a = u2()
		case 9, 10, 12:
			item.a = u2()
			item.b = u2()
		default:
			t.Fatalf("unexpected constant pool tag %d at index %d", tag, i)
		}
		c.cp[i] = item
	}
	c.access = u2()
	c.this = u2()
	c.super = u2()
	interfaces := int(u2())
	for i := 0; i < interfaces; i++ {
		u2()
	}
	fields := int(u2())
	for i := 0; i < fields; i++ {
		access := u2()
		name := c.cpUTF8(u2())
		desc := c.cpUTF8(u2())
		attrs := int(u2())
		for j := 0; j < attrs; j++ {
			u2()
			n := int(u4())
			need(n)
			pos += n
		}
		c.fields = append(c.fields, testField{access: access, name: name, desc: desc})
	}
	methods := int(u2())
	for i := 0; i < methods; i++ {
		m := testMethod{access: u2()}
		m.name = c.cpUTF8(u2())
		m.desc = c.cpUTF8(u2())
		attrs := int(u2())
		for j := 0; j < attrs; j++ {
			attrName := c.cpUTF8(u2())
			n := int(u4())
			need(n)
			attr := data[pos : pos+n]
			pos += n
			if attrName != "Code" {
				continue
			}
			if len(attr) < 8 {
				t.Fatalf("short Code attribute")
			}
			m.maxStack = binary.BigEndian.Uint16(attr[0:])
			m.maxLocals = binary.BigEndian.Uint16(attr[2:])
			codeLen := int(binary.BigEndian.Uint32(attr[4:]))
			if 8+codeLen+4 > len(attr) {
				t.Fatalf("invalid Code attribute length")
			}
			m.code = append([]byte(nil), attr[8:8+codeLen]...)
			excLen := int(binary.BigEndian.Uint16(attr[8+codeLen:]))
			after := 8 + codeLen + 2 + excLen*8
			if after+2 > len(attr) && excLen != 0 {
				t.Fatalf("invalid exception table")
			}
		}
		c.methods = append(c.methods, m)
	}
	classAttrs := int(u2())
	for i := 0; i < classAttrs; i++ {
		u2()
		n := int(u4())
		need(n)
		pos += n
	}
	if pos != len(data) {
		t.Fatalf("trailing bytes: %d of %d consumed", pos, len(data))
	}
	return c
}

func (c *testClass) cpUTF8(index uint16) string {
	if int(index) >= len(c.cp) || c.cp[index].tag != 1 {
		panic(fmt.Sprintf("cp index %d is not Utf8", index))
	}
	return c.cp[index].utf8
}

func (c *testClass) cpClass(index uint16) string {
	if int(index) >= len(c.cp) || c.cp[index].tag != 7 {
		panic(fmt.Sprintf("cp index %d is not Class", index))
	}
	return c.cpUTF8(c.cp[index].a)
}

func (c *testClass) cpMember(index uint16) (owner, name, desc string) {
	if int(index) >= len(c.cp) || (c.cp[index].tag != 9 && c.cp[index].tag != 10) {
		panic(fmt.Sprintf("cp index %d is not a member ref", index))
	}
	item := c.cp[index]
	owner = c.cpClass(item.a)
	nat := c.cp[item.b]
	if nat.tag != 12 {
		panic("bad NameAndType")
	}
	return owner, c.cpUTF8(nat.a), c.cpUTF8(nat.b)
}

func (c *testClass) method(name string) *testMethod {
	for i := range c.methods {
		if c.methods[i].name == name {
			return &c.methods[i]
		}
	}
	return nil
}

func TestClassWriterGoldenBytes(t *testing.T) {
	cls := NewClass("T")
	cls.AddMethod("m", "()I", accPublic|accStatic, []byte{0x04, 0xac}, 1, 0)
	got := cls.Bytes()
	want := []byte{
		0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x31, 0x00, 0x08, 0x01, 0x00, 0x01, 0x54, 0x07, 0x00,
		0x01, 0x01, 0x00, 0x10, 0x6a, 0x61, 0x76, 0x61, 0x2f, 0x6c, 0x61, 0x6e, 0x67, 0x2f, 0x4f, 0x62,
		0x6a, 0x65, 0x63, 0x74, 0x07, 0x00, 0x03, 0x01, 0x00, 0x04, 0x43, 0x6f, 0x64, 0x65, 0x01, 0x00,
		0x01, 0x6d, 0x01, 0x00, 0x03, 0x28, 0x29, 0x49, 0x00, 0x31, 0x00, 0x02, 0x00, 0x04, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x09, 0x00, 0x06, 0x00, 0x07, 0x00, 0x01, 0x00, 0x05, 0x00, 0x00,
		0x00, 0x0e, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 0x04, 0xac, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("class bytes mismatch\ngot:  %x\nwant: %x", got, want)
	}
	parsed := parseTestClass(t, got)
	if parsed.major != 49 || parsed.minor != 0 {
		t.Fatalf("version = %d.%d, want 49.0", parsed.major, parsed.minor)
	}
	if parsed.access != 0x0031 {
		t.Fatalf("class access = %#x, want public final super", parsed.access)
	}
	if parsed.this != 2 || parsed.super != 4 {
		t.Fatalf("this/super = %d/%d", parsed.this, parsed.super)
	}
	if len(parsed.methods) != 1 {
		t.Fatalf("methods = %d, want 1", len(parsed.methods))
	}
	m := parsed.methods[0]
	if m.name != "m" || m.desc != "()I" || m.access != 0x0009 {
		t.Fatalf("method = %+v", m)
	}
	if m.maxStack != 1 || m.maxLocals != 0 || !bytes.Equal(m.code, []byte{0x04, 0xac}) {
		t.Fatalf("code metadata = %+v", m)
	}
}

func TestClassWriterPoolDeduplicationAndFields(t *testing.T) {
	cls := NewClass("D")
	cls.AddField("x", "I", accPublic|accFinal)
	cls.AddField("y", "I", accPublic|accFinal)
	a := cls.newAsm()
	a.pushString("same")
	a.code.op(0x57)
	a.pushString("same")
	a.code.op(0x57)
	code, err := a.done()
	if err != nil {
		t.Fatal(err)
	}
	cls.AddMethod("go", "()V", accPublic|accStatic, append(code, 0xb1), 2, 0)
	parsed := parseTestClass(t, cls.Bytes())
	if parsed.this != 2 {
		t.Fatalf("this = %d", parsed.this)
	}
	if len(parsed.fields) != 2 || parsed.fields[0].name != "x" || parsed.fields[1].name != "y" {
		t.Fatalf("fields = %+v", parsed.fields)
	}
	// The String constant "same" must exist exactly once in the pool.
	count := 0
	for i := 1; i < len(parsed.cp); i++ {
		if parsed.cp[i].tag == 8 && parsed.cpUTF8(parsed.cp[i].a) == "same" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("String pool entries for \"same\" = %d, want 1", count)
	}
}
