package rel

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
)

// AnnotationEnricher 为注解关系（Annotation）映射注解目标并修正 Target 名。
type AnnotationEnricher struct {
	resolver core.SymbolResolver
	fCtx     core.FileContext
	gCtx     core.GlobalContext
}

// EnrichMetadata 将 Source 元素类型映射为注解目标，并去除 Target 的括号后缀。
func (e *AnnotationEnricher) EnrichMetadata(rel *model.DependencyRelation) {
	target := e._mapElementKindToAnnotationTarget(rel.Source)
	rel.Mores[constants.RelAnnotationTarget] = target

	// 修正 Target：仅外部兜底符号可清洗；内部注解元素与全局/文件索引共享指针，
	// 就地改写 Name/QN 会让索引键与元素身份脱节。
	if rel.Target.IsFormExternal {
		rel.Target.Name = strings.Split(rel.Target.Name, "(")[0]
		rel.Target.QualifiedName = strings.Split(rel.Target.QualifiedName, "(")[0]
	}
}

// _mapElementKindToAnnotationTarget 将元素类型映射为注解的 Java Target 语义。
func (e *AnnotationEnricher) _mapElementKindToAnnotationTarget(elem *model.CodeElement) string {
	switch elem.Kind {
	case model.Class, model.Interface, model.Enum:
		return "TYPE"
	case model.KAnnotation:
		// 注解类型上的元注解：JLS ElementType 语义为 ANNOTATION_TYPE。
		return "ANNOTATION_TYPE"
	case model.Field:
		return "FIELD"
	case model.EnumConstant:
		// JLS：枚举常量作为字段，@Target(FIELD) 的注解可标注枚举常量。
		return "FIELD"
	case model.Method:
		return "METHOD"
	case model.Variable:
		if isParam, _ := elem.Extra.Mores[constants.VariableIsParam].(bool); isParam {
			return "PARAMETER"
		}
		return "LOCAL_VARIABLE"
	}
	return "UNKNOWN"
}
