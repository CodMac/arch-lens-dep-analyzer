// Package collectordesugar 处理 Java 语法糖（Record/Enum/默认构造器/Lombok 全系），
// 生成编译器语义上隐式存在的代码元素（IsFormSugar=true）。
// 作为 collector 包的生命周期子阶段（CollectDefinitions 的 Step 5）内嵌其下。
package collectordesugar

import (
	"fmt"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// DeSugar 提供 Java 语法糖元素的生成能力。
type DeSugar struct {
	resolver core.SymbolResolver
}

// NewDeSugar 创建语法糖处理器。
func NewDeSugar(resolver core.SymbolResolver) *DeSugar {
	return &DeSugar{resolver: resolver}
}

// addDef 便捷：以 DefinitionEntry 形态向文件上下文添加定义。
func addDef(fCtx core.FileContext, elem *model.CodeElement, parentQN string, node coreast.Node) {
	fCtx.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: parentQN, Node: node})
}

// =============================================================================
// 原生 Java 语法糖处理 (Native Java Syntactic Sugar)
// =============================================================================

// DesugarDefaultConstructor 为无构造器的类生成默认构造器。
func (c *DeSugar) DesugarDefaultConstructor(elem *model.CodeElement, node coreast.Node, fCtx core.FileContext) {
	body := node.ChildByFieldName("body")
	if body == nil {
		return
	}
	for i := 0; i < body.NamedChildCount(); i++ {
		if body.NamedChild(i).Kind() == "constructor_declaration" {
			return
		}
	}

	// 带有接管构造器生成的 Lombok 注解时跳过默认合成：@Value/@RequiredArgsConstructor/@Builder
	// 不生成无参构造器，@NoArgsConstructor/@Data 由 Lombok 生成器产出（语义一致）。
	if c.hasLombokConstructorAnnotation(elem) {
		return
	}

	consName := elem.Name
	consQN := c.resolver.BuildQualifiedName(elem.QualifiedName, consName+"()")
	if _, ok := fCtx.FindByQualifiedName(consQN); !ok {
		addDef(fCtx, &model.CodeElement{
			Kind:          model.Method,
			Name:          consName,
			QualifiedName: consQN,
			Path:          fCtx.FilePath(),
			Location:      elem.Location,
			Signature:     fmt.Sprintf("public %s()", consName),
			Extra: &model.Extra{
				Modifiers:   make([]string, 0),
				Annotations: make([]string, 0),
				Mores: map[string]interface{}{
					constants.MethodIsConstructor: true,
					constants.MethodIsImplicit:    true,
				},
			},
			IsFormSugar: true,
		}, elem.QualifiedName, node)
	}
}

// DesugarEnumMethods 为枚举生成 values() 与 valueOf(String) 方法。
func (c *DeSugar) DesugarEnumMethods(elem *model.CodeElement, node coreast.Node, fCtx core.FileContext) {
	vQN := c.resolver.BuildQualifiedName(elem.QualifiedName, "values()")
	if _, ok := fCtx.FindByQualifiedName(vQN); !ok {
		addDef(fCtx, &model.CodeElement{
			Kind: model.Method, Name: "values", QualifiedName: vQN, Path: fCtx.FilePath(), Location: elem.Location, IsFormSugar: true,
			Signature: fmt.Sprintf("public static %s[] values()", elem.Name),
			Extra: &model.Extra{
				Modifiers:   make([]string, 0),
				Annotations: make([]string, 0),
				Mores: map[string]interface{}{
					constants.MethodIsConstructor: false,
					constants.MethodIsImplicit:    true,
					constants.MethodReturnType:    elem.Name + "[]",
				},
			},
		}, elem.QualifiedName, node)
	}

	voQN := c.resolver.BuildQualifiedName(elem.QualifiedName, "valueOf(String)")
	if _, ok := fCtx.FindByQualifiedName(voQN); !ok {
		addDef(fCtx, &model.CodeElement{
			Kind: model.Method, Name: "valueOf", QualifiedName: voQN, Path: fCtx.FilePath(), Location: elem.Location, IsFormSugar: true,
			Signature: fmt.Sprintf("public static %s valueOf(String name)", elem.Name),
			Extra: &model.Extra{
				Modifiers:   make([]string, 0),
				Annotations: make([]string, 0),
				Mores: map[string]interface{}{
					constants.MethodIsConstructor: false,
					constants.MethodIsImplicit:    true,
					constants.MethodReturnType:    elem.Name,
					constants.MethodParameters:    []string{"String name"},
				},
			},
		}, elem.QualifiedName, node)
	}
}

// DesugarRecordMembers 为 Record 生成组件字段与访问器方法、全参构造器。
func (c *DeSugar) DesugarRecordMembers(elem *model.CodeElement, node coreast.Node, fCtx core.FileContext) {
	paramList := helper.FindNamedChildOfType(node, "formal_parameters")
	if paramList == nil {
		return
	}

	type component struct{ name, vType string }
	var comps []component
	for i := 0; i < paramList.NamedChildCount(); i++ {
		child := paramList.NamedChild(i)
		if child.Kind() == "formal_parameter" {
			comps = append(comps, component{
				name: helper.GetNodeContent(child.ChildByFieldName("name"), *fCtx.SourceBytes()),
				// 记录组件类型可能带 type-use 注解（`@Nullable String`、
				// `McpClientCommonProperties.@Nullable Protocol`、`float @Nullable[]`）。
				// 它们会泄漏进组件字段 raw_type、访问器签名与规范构造器参数 QN，
				// 必须与普通方法/字段一致地剥离（并归一化数组维度空白）。
				vType: helper.NormalizeTypeText(helper.GetNodeContent(child.ChildByFieldName("type"), *fCtx.SourceBytes())),
			})
		}
	}

	for _, comp := range comps {
		fieldQN := c.resolver.BuildQualifiedName(elem.QualifiedName, comp.name)
		if defs, _ := fCtx.FindByShortName(comp.name); len(defs) > 0 {
			for _, d := range defs {
				if d.Element.QualifiedName == fieldQN {
					d.Element.Kind = model.Field
					// Record 组件字段由源码变量改写而来，补齐字段语义元数据，与 FieldEnricher 产出对齐。
					// 保留 variable 键不删（extractor/rel 双键查询兼容），仅补字段标准键。
					d.Element.Extra.Mores[constants.FieldIsRecordComponent] = true
					d.Element.Extra.Mores[constants.FieldIsFinal] = true
					// 其余字段标准键与 FieldEnricher 对齐：Record 组件是实例字段，
					// 既非 static 也非编译期常量。缺失会让按 Kind+键 消费的探针/下游
					// 把组件字段误判为「元数据不完整」。
					d.Element.Extra.Mores[constants.FieldIsStatic] = false
					d.Element.Extra.Mores[constants.FieldIsConstant] = false
					if _, ok := d.Element.Extra.Mores[constants.FieldRawType]; !ok {
						d.Element.Extra.Mores[constants.FieldRawType] = comp.vType
					}
				}
			}
		}
		mIdentity := comp.name + "()"
		mQN := c.resolver.BuildQualifiedName(elem.QualifiedName, mIdentity)
		if _, ok := fCtx.FindByQualifiedName(mQN); !ok {
			addDef(fCtx, &model.CodeElement{
				Kind: model.Method, Name: comp.name, QualifiedName: mQN, Path: fCtx.FilePath(), Location: elem.Location, IsFormSugar: true,
				Signature: fmt.Sprintf("public %s %s()", comp.vType, comp.name),
				Extra: &model.Extra{
					Modifiers:   make([]string, 0),
					Annotations: make([]string, 0),
					Mores: map[string]interface{}{
						constants.MethodIsConstructor: false,
						constants.MethodIsImplicit:    true,
						constants.MethodReturnType:    comp.vType,
					},
				},
			}, elem.QualifiedName, node)
		}
	}

	var pTypes []string
	for _, comp := range comps {
		pTypes = append(pTypes, strings.TrimSpace(helper.StripGenericArgs(comp.vType)))
	}
	cIdentity := fmt.Sprintf("%s(%s)", elem.Name, strings.Join(pTypes, ","))
	cQN := c.resolver.BuildQualifiedName(elem.QualifiedName, cIdentity)
	if _, ok := fCtx.FindByQualifiedName(cQN); !ok {
		var pStrings []string
		for _, comp := range comps {
			pStrings = append(pStrings, comp.vType+" "+comp.name)
		}
		addDef(fCtx, &model.CodeElement{
			Kind: model.Method, Name: elem.Name, QualifiedName: cQN, Path: fCtx.FilePath(), Location: elem.Location, IsFormSugar: true,
			Signature: fmt.Sprintf("public %s(%s)", elem.Name, strings.Join(pStrings, ", ")),
			Extra: &model.Extra{
				Modifiers:   make([]string, 0),
				Annotations: make([]string, 0),
				Mores: map[string]interface{}{
					constants.MethodIsConstructor: true,
					constants.MethodIsImplicit:    true,
					constants.MethodParameters:    pStrings,
				},
			},
		}, elem.QualifiedName, node)
	}

	// Record 隐式 Object 方法：equals(Object) / hashCode() / toString()。
	// 若用户已显式定义同名方法则跳过（FindByQualifiedName 已包含源码定义与语法糖定义）。
	recordObjectMethods := []struct {
		name      string
		identity  string
		signature string
		retType   string
		params    []string
	}{
		{"equals", "equals(Object)", "public boolean equals(Object o)", "boolean", []string{"Object o"}},
		{"hashCode", "hashCode()", "public int hashCode()", "int", nil},
		{"toString", "toString()", "public String toString()", "String", nil},
	}
	for _, m := range recordObjectMethods {
		mQN := c.resolver.BuildQualifiedName(elem.QualifiedName, m.identity)
		if _, ok := fCtx.FindByQualifiedName(mQN); ok {
			continue
		}
		mores := map[string]interface{}{
			constants.MethodIsConstructor: false,
			constants.MethodIsImplicit:    true,
			constants.MethodReturnType:    m.retType,
		}
		if len(m.params) > 0 {
			mores[constants.MethodParameters] = m.params
		}
		addDef(fCtx, &model.CodeElement{
			Kind: model.Method, Name: m.name, QualifiedName: mQN, Path: fCtx.FilePath(), Location: elem.Location, IsFormSugar: true,
			Signature: m.signature,
			Extra: &model.Extra{
				Modifiers:   make([]string, 0),
				Annotations: make([]string, 0),
				Mores:       mores,
			},
		}, elem.QualifiedName, node)
	}
}

// =============================================================================
