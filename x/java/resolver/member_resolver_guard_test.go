package resolver

import (
	"testing"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javactx "github.com/CodMac/arch-lens-dep-analyzer/x/java/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_builder"
)

// stubResolver 是仅用于构造 GlobalContext 的最小 SymbolResolver 桩。
// MemberResolver 测试直接调用 NewMemberResolver，不经过 gc.Resolver()，
// 故此处所有解析方法返回 nil 即可，仅 BuildQualifiedName 需与引擎一致。
type stubResolver struct{}

func (stubResolver) BuildQualifiedName(parentQN, name string) string {
	if parentQN == "" || parentQN == "." {
		return name
	}
	return parentQN + "." + name
}
func (stubResolver) IsPrimitive(string) bool { return false }
func (stubResolver) ResolveType(core.GlobalContext, core.FileContext, string, model.ElementKind) *model.CodeElement {
	return nil
}
func (stubResolver) ResolveFunc(core.GlobalContext, core.FileContext, coreast.Node, string, string) *model.CodeElement {
	return nil
}
func (stubResolver) ResolveVar(core.GlobalContext, core.FileContext, coreast.Node, string, string) *model.CodeElement {
	return nil
}
func (stubResolver) ResolveAction(core.GlobalContext, core.FileContext, coreast.Node, model.DependencyType) *model.CodeElement {
	return nil
}

// guardEnv 是构造好的全局上下文 + 文件上下文。
type guardEnv struct {
	gc core.GlobalContext
	fc *javactx.FileContext
}

// newGuardEnv 构造 Java GlobalContext/FileContext，测试元素统一登记在 "M.java"。
func newGuardEnv() *guardEnv {
	fc := javactx.NewFileContext("M.java", "test", nil, nil)
	gc := javactx.NewGlobalContext(stubResolver{}, symbol_builder.New())
	return &guardEnv{gc: gc, fc: fc}
}

// typeDef 向文件上下文追加一个类型元素（Class/Interface）。
// supers 依据 kind 写入对应 Mores 键：
//   - Class：ClassSuperClass（首个）+ ClassImplementedInterfaces（其余）
//   - Interface：InterfaceImplementedInterfaces（全部）
func (e *guardEnv) typeDef(qn string, kind model.ElementKind, parentQN string, supers ...string) *model.CodeElement {
	mores := map[string]interface{}{}
	if kind == model.Interface {
		if len(supers) > 0 {
			mores[constants.InterfaceImplementedInterfaces] = supers
		}
	} else {
		if len(supers) > 0 {
			mores[constants.ClassSuperClass] = supers[0]
			if len(supers) > 1 {
				mores[constants.ClassImplementedInterfaces] = supers[1:]
			}
		}
	}
	elem := &model.CodeElement{
		Kind:          kind,
		Name:          shortName(qn),
		QualifiedName: qn,
		Path:          "M.java",
		IsFormSource:  true,
		Extra:         &model.Extra{Modifiers: []string{"public"}, Mores: mores},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: parentQN})
	return elem
}

// methodDef 追加一个 public static 方法成员（供静态/实例调用解析）。
func (e *guardEnv) methodDef(ownerQN, nameWithParam string) *model.CodeElement {
	elem := &model.CodeElement{
		Kind:          model.Method,
		Name:          methodShortName(nameWithParam),
		QualifiedName: ownerQN + "." + nameWithParam,
		Path:          "M.java",
		IsFormSource:  true,
		Extra:         &model.Extra{Modifiers: []string{"public", "static"}},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: ownerQN})
	return elem
}

// fieldDef 追加一个 public 字段成员。
func (e *guardEnv) fieldDef(ownerQN, name string) *model.CodeElement {
	elem := &model.CodeElement{
		Kind:          model.Field,
		Name:          name,
		QualifiedName: ownerQN + "." + name,
		Path:          "M.java",
		IsFormSource:  true,
		Extra:         &model.Extra{Modifiers: []string{"public"}},
	}
	e.fc.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: ownerQN})
	return elem
}

// build 将文件内全部定义登记进全局上下文。
func (e *guardEnv) build() {
	e.gc.RegisterFileContext(e.fc)
}

func shortName(qn string) string {
	for i := len(qn) - 1; i >= 0; i-- {
		if qn[i] == '.' {
			return qn[i+1:]
		}
	}
	return qn
}

func methodShortName(sig string) string {
	for i := 0; i < len(sig); i++ {
		if sig[i] == '(' {
			return sig[:i]
		}
	}
	return sig
}

// timeout 是循环继承用例的返回上限。守卫正确时调用应近乎瞬时返回，
// 2s 仅用于让挂死显式失败而非拖到 Go 测试全局超时。
const guardTimeout = 2 * time.Second

// callMethodTimeout 在超时保护下调用 ResolveMethod，超时即判挂死。
func callMethodTimeout(t *testing.T, mr *MemberResolver, container *model.CodeElement, symbol string) *model.CodeElement {
	t.Helper()
	ch := make(chan *model.CodeElement, 1)
	go func() { ch <- mr.ResolveMethod(container, symbol, 0, nil, false) }()
	select {
	case got := <-ch:
		return got
	case <-time.After(guardTimeout):
		t.Fatalf("ResolveMethod(%q) hung beyond %v (recursion guard failed)", symbol, guardTimeout)
		return nil
	}
}

// callFieldTimeout 在超时保护下调用 ResolveField。
func callFieldTimeout(t *testing.T, mr *MemberResolver, container *model.CodeElement, symbol string, isStatic bool) *model.CodeElement {
	t.Helper()
	ch := make(chan *model.CodeElement, 1)
	go func() { ch <- mr.ResolveField(container, symbol, isStatic) }()
	select {
	case got := <-ch:
		return got
	case <-time.After(guardTimeout):
		t.Fatalf("ResolveField(%q) hung beyond %v (recursion guard failed)", symbol, guardTimeout)
		return nil
	}
}

// TestMemberResolver_CyclicClassInheritance 断言循环类继承（A extends B、B extends A）
// 下 ResolveMethod/ResolveField 均能快速返回，不无限递归。
func TestMemberResolver_CyclicClassInheritance(t *testing.T) {
	env := newGuardEnv()
	a := env.typeDef("A", model.Class, "", "B")
	env.typeDef("B", model.Class, "", "A")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)

	// 两个类都没有 foo/x：环检测应终止搜索并返回 nil（无候选）。
	if got := callMethodTimeout(t, mr, a, "foo"); got != nil {
		t.Errorf("ResolveMethod(A.foo) on cyclic inheritance = %q, want nil", got.QualifiedName)
	}
	if got := callFieldTimeout(t, mr, a, "x", false); got != nil {
		t.Errorf("ResolveField(A.x) on cyclic inheritance = %q, want nil", got.QualifiedName)
	}
}

// TestMemberResolver_CyclicInterfaceInheritance 断言循环接口继承（I extends J、J extends I）
// 下 ResolveMethod 快速返回。
func TestMemberResolver_CyclicInterfaceInheritance(t *testing.T) {
	env := newGuardEnv()
	i := env.typeDef("I", model.Interface, "", "J")
	env.typeDef("J", model.Interface, "", "I")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)
	if got := callMethodTimeout(t, mr, i, "foo"); got != nil {
		t.Errorf("ResolveMethod(I.foo) on cyclic interface inheritance = %q, want nil", got.QualifiedName)
	}
}

// TestMemberResolver_SelfInheritance 断言自继承（A extends A）快速返回 nil。
func TestMemberResolver_SelfInheritance(t *testing.T) {
	env := newGuardEnv()
	a := env.typeDef("A", model.Class, "", "A")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)
	if got := callMethodTimeout(t, mr, a, "foo"); got != nil {
		t.Errorf("ResolveMethod(A.foo) on self inheritance = %q, want nil", got.QualifiedName)
	}
	if got := callFieldTimeout(t, mr, a, "x", false); got != nil {
		t.Errorf("ResolveField(A.x) on self inheritance = %q, want nil", got.QualifiedName)
	}
}

// TestMemberResolver_DirectFieldHit 回归：容器自身字段直接命中（不进入继承回溯）。
func TestMemberResolver_DirectFieldHit(t *testing.T) {
	env := newGuardEnv()
	a := env.typeDef("A", model.Class, "")
	env.fieldDef("A", "own")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)
	got := callFieldTimeout(t, mr, a, "own", false)
	if got == nil || got.QualifiedName != "A.own" {
		t.Fatalf("ResolveField(A.own) = %v, want A.own", got)
	}
}

// TestMemberResolver_InterfaceFieldInheritance 回归：接口继承解析接口字段，
// 覆盖 resolveFromInheritanceGuarded 的 InterfaceImplementedInterfaces 正向分支。
func TestMemberResolver_InterfaceFieldInheritance(t *testing.T) {
	env := newGuardEnv()
	api := env.typeDef("I", model.Interface, "", "J")
	env.typeDef("J", model.Interface, "")
	env.fieldDef("J", "f")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)
	got := callFieldTimeout(t, mr, api, "f", false)
	if got == nil || got.QualifiedName != "J.f" {
		t.Fatalf("ResolveField(I.f) = %v, want J.f", got)
	}
}

// TestMemberResolver_NormalInheritance 回归：正常继承链仍能解析父类成员，
// 守卫不得误伤合法的多级继承回溯。
func TestMemberResolver_NormalInheritance(t *testing.T) {
	env := newGuardEnv()
	// Grand <- Parent <- Child，方法/字段定义在 Grand。
	env.typeDef("Grand", model.Class, "")
	env.methodDef("Grand", "foo()")
	env.fieldDef("Grand", "count")
	env.typeDef("Parent", model.Class, "", "Grand")
	child := env.typeDef("Child", model.Class, "", "Parent")
	env.build()

	mr := NewMemberResolver(env.gc, env.fc)

	gotMethod := callMethodTimeout(t, mr, child, "foo")
	if gotMethod == nil || gotMethod.QualifiedName != "Grand.foo()" {
		t.Fatalf("ResolveMethod(Child.foo) = %v, want Grand.foo()", gotMethod)
	}
	gotField := callFieldTimeout(t, mr, child, "count", false)
	if gotField == nil || gotField.QualifiedName != "Grand.count" {
		t.Fatalf("ResolveField(Child.count) = %v, want Grand.count", gotField)
	}
}
