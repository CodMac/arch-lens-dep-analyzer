package astutil

import (
	"testing"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
)

// fakeNode 仅实现 NodeText / ExtractLocation 需要的两个方法。
type fakeNode struct {
	text string
	sp   coreast.Point
	ep   coreast.Point
}

func (n *fakeNode) Kind() string                                  { return "" }
func (n *fakeNode) Utf8Text(src []byte) string                    { return n.text }
func (n *fakeNode) ChildByFieldName(string) coreast.Node          { return nil }
func (n *fakeNode) ChildByFieldNameRecursive(string) coreast.Node { return nil }
func (n *fakeNode) NamedChild(int) coreast.Node                   { return nil }
func (n *fakeNode) NamedChildCount() int                          { return 0 }
func (n *fakeNode) Child(int) coreast.Node                        { return nil }
func (n *fakeNode) ChildCount() int                               { return 0 }
func (n *fakeNode) Parent() coreast.Node                          { return nil }
func (n *fakeNode) PrevSibling() coreast.Node                     { return nil }
func (n *fakeNode) StartByte() int                                { return 0 }
func (n *fakeNode) EndByte() int                                  { return 0 }
func (n *fakeNode) StartPoint() coreast.Point                     { return n.sp }
func (n *fakeNode) EndPoint() coreast.Point                       { return n.ep }
func (n *fakeNode) IsNamed() bool                                 { return true }
func (n *fakeNode) IsError() bool                                 { return false }
func (n *fakeNode) Equal(coreast.Node) bool                       { return false }
func (n *fakeNode) String() string                                { return "" }

func TestNodeTextTrimPolicy(t *testing.T) {
	n := &fakeNode{text: "  int x  "}
	if got := NodeText(n, nil, true); got != "int x" {
		t.Fatalf("trim=true got %q, want %q", got, "int x")
	}
	if got := NodeText(n, nil, false); got != "  int x  " {
		t.Fatalf("trim=false got %q, want %q", got, "  int x  ")
	}
	if got := NodeText(nil, nil, true); got != "" {
		t.Fatalf("nil node got %q, want empty", got)
	}
}

func TestExtractLocationColumnBase(t *testing.T) {
	n := &fakeNode{sp: coreast.Point{Row: 2, Column: 4}, ep: coreast.Point{Row: 3, Column: 6}}

	j := ExtractLocation(n, "A.java", false)
	if j.StartLine != 3 || j.EndLine != 4 {
		t.Fatalf("line not 1-based: %+v", j)
	}
	if j.StartColumn != 4 || j.EndColumn != 6 {
		t.Fatalf("java column should be 0-based: %+v", j)
	}

	c := ExtractLocation(n, "a.cpp", true)
	if c.StartColumn != 5 || c.EndColumn != 7 {
		t.Fatalf("cpp column should be 1-based: %+v", c)
	}

	if ExtractLocation(nil, "x", true) != nil {
		t.Fatal("nil node should yield nil location")
	}
}
