package ast

import "strings"

// Type is a structural, JSON-serializable type shared with later compiler stages.
// Unknown is only used while inferring locals; error marks invalid expressions.
type Type struct {
	Kind       string `json:"kind"`
	Element    *Type  `json:"element,omitempty"`
	Parameters []Type `json:"parameters,omitempty"`
	Results    []Type `json:"results,omitempty"`
	Elements   []Type `json:"elements,omitempty"`
}

var (
	IntType      = Type{Kind: "int"}
	BoolType     = Type{Kind: "bool"}
	IntArrayType = Type{Kind: "array", Element: &IntType}
	UnknownType  = Type{Kind: "unknown"}
	ErrorType    = Type{Kind: "error"}
)

func (t Type) String() string {
	switch t.Kind {
	case "array":
		if t.Element != nil {
			return t.Element.String() + "[]"
		}
	case "tuple":
		return "(" + typeList(t.Elements) + ")"
	case "func":
		return "func(" + typeList(t.Parameters) + ") -> (" + typeList(t.Results) + ")"
	}
	return t.Kind
}

func typeList(types []Type) string {
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = t.String()
	}
	return strings.Join(names, ", ")
}

// Equal implements structural equality; there are no implicit conversions.
func (t Type) Equal(other Type) bool {
	if t.Kind != other.Kind {
		return false
	}
	if (t.Element == nil) != (other.Element == nil) {
		return false
	}
	if t.Element != nil && !t.Element.Equal(*other.Element) {
		return false
	}
	return equalTypes(t.Parameters, other.Parameters) && equalTypes(t.Results, other.Results) && equalTypes(t.Elements, other.Elements)
}

func equalTypes(a, b []Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}
