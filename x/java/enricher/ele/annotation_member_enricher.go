package ele

import (
	"fmt"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// AnnotationMemberEnricher 为注解类型中的元素方法生成默认值与签名。
type AnnotationMemberEnricher struct {
	fCtx core.FileContext
}

// EnrichMetadata 填充注解元素 Mores（是否注解方法、默认值）与 Signature。
func (e *AnnotationMemberEnricher) EnrichMetadata(elem *model.CodeElement, node coreast.Node) {
	srcs := e.fCtx.SourceBytes()

	elem.Extra.Mores[constants.MethodIsAnnotation] = true

	if valNode := node.ChildByFieldName("value"); valNode != nil {
		elem.Extra.Mores[constants.MethodDefaultValue] = helper.GetNodeContent(valNode, *srcs)
	}

	if typeNode := node.ChildByFieldName("type"); typeNode != nil {
		// 剥离 type-use 注解，避免注解泄漏进 return_type 与 return_type_with_qn。
		vType := helper.StripTypeUseAnnotations(helper.GetNodeContent(typeNode, *srcs))
		// 注解元素方法与普通方法一样有返回类型：记录到 Mores，
		// 供 Binder 解析 return_type_with_qn、Extractor 产出 RETURN 关系。
		elem.Extra.Mores[constants.MethodReturnType] = vType
		elem.Signature = fmt.Sprintf("%s %s()", vType, elem.Name)
	}
}
