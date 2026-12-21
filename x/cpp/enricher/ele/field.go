package ele

import (
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (e *Enricher) enrichField(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if t := node.ChildByFieldName("type"); t != nil {
		raw := declarator.NormalizeTypeText(helper.GetNodeContent(t, src))
		mores[constants.FieldRawType] = raw
		if args := helper.TemplateArgs(raw); len(args) > 0 {
			mores[constants.TemplateArgs] = args
		}
	}
	if dt := declarator.DeclTypeText(node, elem.Name, src); dt != "" {
		mores[constants.FieldDeclType] = dt
		if helper.IsFunctionPointerDeclType(dt) {
			mores[constants.FieldIsFunctionPointer] = true
			if sig := helper.FunctionPointerSignature(dt); sig != "" {
				mores[constants.FieldSignature] = sig
			}
		}
	}
	static, _, isConst := declarator.ScanStorage(node, src)
	if static {
		mores[constants.FieldIsStatic] = true
	}
	if isConst {
		mores[constants.FieldIsConst] = true
	}
}
