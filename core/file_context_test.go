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

// TestFileContextRebuildIndexAfterNameMutation 就地改写 Name 后，短名索引必须同步：
// 否则按新名字查不到、按旧名字仍命中，与 Definitions() 脱节。
func TestFileContextRebuildIndexAfterNameMutation(t *testing.T) {
	fc := NewBaseFileContext("a.java", nil, nil)
	entry := def("A.f()", "a.java", model.Method)
	entry.Element.Name = "f"
	fc.AddDefinition(entry)

	entry.Element.Name = "g"
	if _, ok := fc.FindByShortName("g"); ok {
		t.Fatal("未重建索引前不应命中新短名")
	}
	fc.RebuildIndex()

	if defs, ok := fc.FindByShortName("g"); !ok || len(defs) != 1 || defs[0] != entry {
		t.Fatalf("重建后新短名应命中同一条目，got %v ok=%v", defs, ok)
	}
	if _, ok := fc.FindByShortName("f"); ok {
		t.Fatal("重建后旧短名不应命中")
	}
	if got, ok := fc.FindByQualifiedName("A.f()"); !ok || got != entry {
		t.Fatal("重建不应改变未变 QN 的命中")
	}
}

// TestFileContextRebuildIndexPreservesDeclDefFirstOccurrence 声明→定义原地替换后
// 重建，declDefIndex 仍以同键首条为定义优先目标。
func TestFileContextRebuildIndexPreservesDeclDefFirstOccurrence(t *testing.T) {
	fc := NewBaseFileContext("a.cpp", nil, nil)
	fc.SetIndexPolicy(testFilePolicy{})
	decl := def("S::m()", "a.cpp", model.Method)
	decl.Element.GetMores()[testIsDeclKey] = true
	fc.AddDefinition(decl)
	defn := def("S::m()", "a.cpp", model.Method)
	fc.AddDefinition(defn) // 同键声明→定义：原地替换为 defn

	fc.RebuildIndex()

	if got := len(fc.Definitions()); got != 1 {
		t.Fatalf("原地替换后应仅 1 条，got %d", got)
	}
	entry, ok := fc.FindByQualifiedName("S::m()")
	if !ok || entry != defn {
		t.Fatalf("重建后应命中定义条目，got %+v", entry)
	}
}

// dupFilePolicy 在同键（QN+Kind）且非声明→定义替换时保留第二个条目（C/C++
// 条件编译两分支各定义一次），用于验证重建索引不合并副本。
type dupFilePolicy struct{ testFilePolicy }

func (dupFilePolicy) KeepDuplicateDefinition(old, new *DefinitionEntry) bool { return true }

// TestFileContextRebuildIndexPreservesDuplicateEntries 同键副本（条件编译两分支）
// 在重建后必须仍保留为两条，QN/Kind 索引均含两条。
func TestFileContextRebuildIndexPreservesDuplicateEntries(t *testing.T) {
	fc := NewBaseFileContext("a.cpp", nil, nil)
	fc.SetIndexPolicy(dupFilePolicy{})
	a := def("f()", "a.cpp", model.Function)
	b := def("f()", "a.cpp", model.Function)
	fc.AddDefinition(a)
	fc.AddDefinition(b)

	if got := len(fc.Definitions()); got != 2 {
		t.Fatalf("副本应保留两条，got %d", got)
	}
	fc.RebuildIndex()

	if got := len(fc.qualifiedNameMap["f()"]); got != 2 {
		t.Fatalf("重建后 QN 索引应含两条副本，got %d", got)
	}
	if got := len(fc.kindMap[model.Function]); got != 2 {
		t.Fatalf("重建后 Kind 索引应含两条副本，got %d", got)
	}
	if len(fc.Definitions()) != 2 {
		t.Fatal("重建不应合并副本")
	}
}
