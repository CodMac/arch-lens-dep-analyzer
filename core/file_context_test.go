package core

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestFileContextQNIndexDefinitionPriority 同 QN 不同 Kind（定义 + 声明）时，
// FindByQualifiedName 必须定义优先，且不随后注册顺序变化。
func TestFileContextQNIndexDefinitionPriority(t *testing.T) {
	fc := NewBaseFileContext("a.cpp", nil, nil)
	fc.SetIndexPolicy(testFilePolicy{})
	// 先注册定义、后注册声明：单值 QN 索引会被后到的声明覆盖。
	fc.AddDefinition(def("S::m()", "a.cpp", model.Method))
	fc.AddDefinition(def("S::m()", "a.cpp", model.MethodDecl))

	entry, ok := fc.FindByQualifiedName("S::m()")
	if !ok {
		t.Fatal("FindByQualifiedName should find S::m()")
	}
	if entry.Element.Kind != model.Method {
		t.Fatalf("should prefer definition, got kind %s", entry.Element.Kind)
	}

	// 两个条目都应保留在文件定义列表中。
	if got := len(fc.Definitions()); got != 2 {
		t.Fatalf("expected decl+def coexist, got %d", got)
	}
}

// TestFileContextDeclDefReplaceSameKind 同 QN 同 Kind 的声明→定义应原地替换
// （C：`struct Fwd;` 后 `struct Fwd {};`）。
func TestFileContextDeclDefReplaceSameKind(t *testing.T) {
	fc := NewBaseFileContext("a.c", nil, nil)
	fc.SetIndexPolicy(testFilePolicy{})
	decl := def("Fwd", "a.c", model.Struct)
	decl.Element.GetMores()[testIsDeclKey] = true
	fc.AddDefinition(decl)
	fc.AddDefinition(def("Fwd", "a.c", model.Struct))

	if got := len(fc.Definitions()); got != 1 {
		t.Fatalf("expected in-place replace, got %d definitions", got)
	}
	entry, ok := fc.FindByQualifiedName("Fwd")
	if !ok || isDeclEntry(entry) {
		t.Fatalf("expected definition after replace, got %+v", entry)
	}
}

// TestFileContextZeroValueUsable 零值 BaseFileContext 应可安全注册定义与导入。
func TestFileContextZeroValueUsable(t *testing.T) {
	var fc BaseFileContext
	fc.AddDefinition(def("f()", "a.c", model.Function))
	fc.AddImport("a.h", &ImportInfo{RawImportPath: "a.h"})

	if got := len(fc.Definitions()); got != 1 {
		t.Fatalf("expected 1 definition, got %d", got)
	}
	if _, ok := fc.FindByQualifiedName("f()"); !ok {
		t.Fatal("zero-value context should index definitions")
	}
}

// TestFileContextReturnsCopies 返回的切片/映射应为副本，篡改不影响内部索引。
func TestFileContextReturnsCopies(t *testing.T) {
	fc := NewBaseFileContext("a.c", nil, nil)
	fc.AddDefinition(def("f()", "a.c", model.Function))
	fc.AddImport("a.h", &ImportInfo{RawImportPath: "a.h"})

	defs := fc.Definitions()
	defs[0] = nil
	if fc.Definitions()[0] == nil {
		t.Fatal("Definitions should return a copy")
	}

	imports := fc.Imports()
	delete(imports, "a.h")
	if _, ok := fc.Imports()["a.h"]; !ok {
		t.Fatal("Imports should return a copy")
	}

	byName, _ := fc.FindByShortName("f()")
	byName[0] = nil
	if entries, _ := fc.FindByShortName("f()"); entries[0] == nil {
		t.Fatal("FindByShortName should return a copy")
	}
}

// TestFileContextRebuildIndexAfterMutation 就地改写 QN/Kind 后，文件索引必须
// 与 Definitions() 一致：旧键不可再命中，新 QN/Kind/短名均可命中。
//
// 触发场景：Java 变量作用域重挂改写 QN（foreach/catch/try 变量）、Record 组件
// Variable→Field。不重建索引会让文件内查找按旧键未命中而回退全局主索引，
// 跨文件同 QN 时解析到别的文件。
func TestFileContextRebuildIndexAfterMutation(t *testing.T) {
	fc := NewBaseFileContext("a.java", nil, nil)
	entry := def("A.run().v", "a.java", model.Variable)
	entry.Element.Name = "v"
	fc.AddDefinition(entry)

	entry.Element.QualifiedName = "A.run().block$1.v"
	entry.Element.Kind = model.Field
	entry.ParentQN = "A.run().block$1"

	if _, ok := fc.FindByQualifiedName("A.run().block$1.v"); ok {
		t.Fatal("未重建索引前不应命中新 QN")
	}
	fc.RebuildIndex()

	got, ok := fc.FindByQualifiedName("A.run().block$1.v")
	if !ok || got.Element.Kind != model.Field {
		t.Fatalf("重建后应命中新 QN+Kind，got %v ok=%v", got, ok)
	}
	if _, ok := fc.FindByQualifiedName("A.run().v"); ok {
		t.Fatal("重建后旧 QN 不应命中")
	}
	if _, ok := fc.FindByKind(model.Field); !ok {
		t.Fatal("重建后 FindByKind(Field) 应命中")
	}
	if defs, ok := fc.FindByShortName("v"); !ok || len(defs) != 1 {
		t.Fatalf("重建后短名索引应保留，got %v ok=%v", defs, ok)
	}
}
