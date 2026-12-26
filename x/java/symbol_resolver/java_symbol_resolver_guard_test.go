package symbol_resolver

import (
	"testing"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javactx "github.com/CodMac/arch-lens-dep-analyzer/x/java/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_builder"
)

// srEnv 是符号解析测试的全局/文件上下文。
type srEnv struct {
	r  *SymbolResolver
	gc core.GlobalContext
	fc *javactx.FileContext
}

func newSREnv() *srEnv {
	fc := javactx.NewFileContext("S.java", "test", nil, nil)
	gc := javactx.NewGlobalContext(New(), symbol_builder.New())
	return &srEnv{r: New(), gc: gc, fc: fc}
}

// typeDef 追加类型元素，supers 写入类继承 Mores。
func (e *srEnv) typeDef(qn string, kind model.ElementKind, parentQN string, supers ...string) *model.CodeElement {
	mores := map[string]interface{}{}
	if len(supers) > 0 {
		mores[constants.ClassSuperClass] = supers[0]
		if len(supers) > 1 {
			mores[constants.ClassImplementedInterfaces] = supers[1:]
		}
	}
	elem := &model.CodeElement{
		Kind:          kind,
		Name:          srShortName(qn),
		QualifiedName: qn,
		Path:          "S.java",
		IsFormSource:  true,
		Extra:         &model.Extra{Modifiers: []string{"public"}, Mores: mores},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: parentQN})
	return elem
}

// methodDef 追加 public static 方法成员。
func (e *srEnv) methodDef(ownerQN, sig string) {
	e.fc.AddDefinition(&core.DefinitionEntry{
		Element: &model.CodeElement{
			Kind:          model.Method,
			Name:          srMethodName(sig),
			QualifiedName: ownerQN + "." + sig,
			Path:          "S.java",
			IsFormSource:  true,
			Extra:         &model.Extra{Modifiers: []string{"public", "static"}},
		},
		ParentQN: ownerQN,
	})
}

func (e *srEnv) build() { e.gc.RegisterFileContext(e.fc) }

// fieldDef 追加字段成员；static 控制静态修饰符。
func (e *srEnv) fieldDef(ownerQN, name string, static bool) *model.CodeElement {
	mods := []string{"public"}
	if static {
		mods = append(mods, "static")
	}
	elem := &model.CodeElement{
		Kind:          model.Field,
		Name:          name,
		QualifiedName: ownerQN + "." + name,
		Path:          "S.java",
		IsFormSource:  true,
		Extra:         &model.Extra{Modifiers: mods},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: ownerQN})
	return elem
}

// classImplements 追加一个仅实现接口（无父类）的类，覆盖 ClassImplementedInterfaces 分支。
func (e *srEnv) classImplements(qn string, ifaces ...string) *model.CodeElement {
	elem := &model.CodeElement{
		Kind:          model.Class,
		Name:          srShortName(qn),
		QualifiedName: qn,
		Path:          "S.java",
		IsFormSource:  true,
		Extra: &model.Extra{Modifiers: []string{"public"}, Mores: map[string]interface{}{
			constants.ClassImplementedInterfaces: ifaces,
		}},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem})
	return elem
}

func srShortName(qn string) string {
	for i := len(qn) - 1; i >= 0; i-- {
		if qn[i] == '.' {
			return qn[i+1:]
		}
	}
	return qn
}

func srMethodName(sig string) string {
	for i := 0; i < len(sig); i++ {
		if sig[i] == '(' {
			return sig[:i]
		}
	}
	return sig
}

const srTimeout = 2 * time.Second

// TestResolveInScopeHierarchy_ParentQNSelfLoop 断言 ParentQN 自环（A 的父级指向自身）
// 时作用域链回溯能快速终止，返回 nil。
func TestResolveInScopeHierarchy_ParentQNSelfLoop(t *testing.T) {
	env := newSREnv()
	// A 的 ParentQN == 自身 QN，形成自环。
	a := env.typeDef("A", model.Class, "A")
	env.build()

	ch := make(chan *model.CodeElement, 1)
	go func() {
		ch <- env.r.resolveInScopeHierarchy(env.gc, env.fc, nil, "A", "missing", false, a)
	}()
	select {
	case got := <-ch:
		if got != nil {
			t.Errorf("resolveInScopeHierarchy(self-loop A) = %q, want nil", got.QualifiedName)
		}
	case <-time.After(srTimeout):
		t.Fatalf("resolveInScopeHierarchy(self-loop A) hung beyond %v", srTimeout)
	}
}

// TestResolveInScopeHierarchy_ParentQNMutualLoop 断言 A→B→A 的 ParentQN 互环快速终止。
func TestResolveInScopeHierarchy_ParentQNMutualLoop(t *testing.T) {
	env := newSREnv()
	a := env.typeDef("A", model.Class, "B")
	env.typeDef("B", model.Class, "A")
	env.build()

	ch := make(chan *model.CodeElement, 1)
	go func() {
		ch <- env.r.resolveInScopeHierarchy(env.gc, env.fc, nil, "A", "missing", false, a)
	}()
	select {
	case got := <-ch:
		if got != nil {
			t.Errorf("resolveInScopeHierarchy(mutual loop A<->B) = %q, want nil", got.QualifiedName)
		}
	case <-time.After(srTimeout):
		t.Fatalf("resolveInScopeHierarchy(mutual loop A<->B) hung beyond %v", srTimeout)
	}
}

// TestResolveVar_CyclicInheritance 断言循环类继承下 ResolveVar 快速返回 nil。
func TestResolveVar_CyclicInheritance(t *testing.T) {
	env := newSREnv()
	env.typeDef("A", model.Class, "", "B")
	env.typeDef("B", model.Class, "", "A")
	env.build()

	ch := make(chan *model.CodeElement, 1)
	go func() {
		// receiver=A 走类静态访问分支 -> resolveInScopeHierarchy。
		ch <- env.r.ResolveVar(env.gc, env.fc, nil, "A", "x")
	}()
	select {
	case got := <-ch:
		if got != nil {
			t.Errorf("ResolveVar(A.x) on cyclic inheritance = %q, want nil", got.QualifiedName)
		}
	case <-time.After(srTimeout):
		t.Fatalf("ResolveVar(A.x) on cyclic inheritance hung beyond %v", srTimeout)
	}
}

// TestResolveFunc_CyclicInheritance 断言循环继承下 ResolveFunc 快速返回且为外部兜底符号
// （成员解析无候选 -> align/fallback 生成外部方法），不无限递归。
func TestResolveFunc_CyclicInheritance(t *testing.T) {
	env := newSREnv()
	env.typeDef("A", model.Class, "", "B")
	env.typeDef("B", model.Class, "", "A")
	env.build()

	ch := make(chan *model.CodeElement, 1)
	go func() { ch <- env.r.ResolveFunc(env.gc, env.fc, nil, "A", "foo") }()
	select {
	case got := <-ch:
		if got == nil {
			t.Fatalf("ResolveFunc(A.foo) on cyclic inheritance = nil, want external fallback")
		}
		if got.QualifiedName != "A.foo" || !got.IsFormExternal {
			t.Errorf("ResolveFunc(A.foo) = (QN=%q ext=%v), want (QN=A.foo ext=true)",
				got.QualifiedName, got.IsFormExternal)
		}
	case <-time.After(srTimeout):
		t.Fatalf("ResolveFunc(A.foo) on cyclic inheritance hung beyond %v", srTimeout)
	}
}

// TestResolveInScopeHierarchy_DirectHit 回归：当前作用域直接命中字段时返回该字段，
// 守卫的 Enter/Leave 正常配对且不截断合法命中。
func TestResolveInScopeHierarchy_DirectHit(t *testing.T) {
	env := newSREnv()
	a := env.typeDef("A", model.Class, "")
	env.fieldDef("A", "f", false)
	env.build()

	got := env.r.resolveInScopeHierarchy(env.gc, env.fc, nil, "A", "f", false, a)
	if got == nil || got.QualifiedName != "A.f" {
		t.Fatalf("resolveInScopeHierarchy(A.f) = %v, want A.f", got)
	}
}

// TestResolveVar_InheritedStaticField 回归：子类通过父类继承解析静态字段，
// 覆盖继承回溯的正向分支（父类命中即返回）。
func TestResolveVar_InheritedStaticField(t *testing.T) {
	env := newSREnv()
	env.typeDef("Parent", model.Class, "")
	env.fieldDef("Parent", "f", true)
	env.typeDef("Child", model.Class, "", "Parent")
	env.build()

	got := env.r.ResolveVar(env.gc, env.fc, nil, "Child", "f")
	if got == nil || got.QualifiedName != "Parent.f" {
		t.Fatalf("ResolveVar(Child.f) = %v, want Parent.f", got)
	}
}

// TestResolveVar_InterfaceStaticField 回归：类实现接口时通过 ClassImplementedInterfaces
// 分支解析接口静态字段，覆盖接口继承回溯的正向分支。
func TestResolveVar_InterfaceStaticField(t *testing.T) {
	env := newSREnv()
	env.typeDef("Api", model.Interface, "")
	env.fieldDef("Api", "f", true)
	env.classImplements("Impl", "Api")
	env.build()

	got := env.r.ResolveVar(env.gc, env.fc, nil, "Impl", "f")
	if got == nil || got.QualifiedName != "Api.f" {
		t.Fatalf("ResolveVar(Impl.f) = %v, want Api.f", got)
	}
}

// TestResolveFunc_NormalInheritance 回归：正常继承链下父类静态方法仍解析为内部元素，
// 守卫不得把合法继承链截断为外部符号。
func TestResolveFunc_NormalInheritance(t *testing.T) {
	env := newSREnv()
	env.typeDef("Parent", model.Class, "")
	env.methodDef("Parent", "foo()")
	env.typeDef("Child", model.Class, "", "Parent")
	env.build()

	ch := make(chan *model.CodeElement, 1)
	go func() { ch <- env.r.ResolveFunc(env.gc, env.fc, nil, "Child", "foo") }()
	select {
	case got := <-ch:
		if got == nil || got.QualifiedName != "Parent.foo()" || got.IsFormExternal {
			t.Fatalf("ResolveFunc(Child.foo) = %v, want internal Parent.foo()", got)
		}
	case <-time.After(srTimeout):
		t.Fatalf("ResolveFunc(Child.foo) hung beyond %v", srTimeout)
	}
}
