package symbol_resolver

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// LookupAnySymbol 按精确 QN 查找任意元素（文件内优先，再查全局索引）。
// 用于识别被当作类型实参的非类型符号（枚举常量/宏/变量等）。
func LookupAnySymbol(gc core.GlobalContext, fc core.FileContext, qn string) *model.CodeElement {
	if qn == "" {
		return nil
	}
	if entry, ok := fc.FindByQualifiedName(qn); ok {
		return entry.Element
	}
	if entry, ok := gc.FindByQualifiedName(qn); ok {
		return entry.Element
	}
	return nil
}

// LookupTypeQN 按 QN 查找类型元素（含声明 kind 容忍）。
// 单大写字母 QN 可能是模板类型变量：只接受本文件内的真实类型，
// 避免模板参数 T 被其它文件的 struct T 污染。
func LookupTypeQN(gc core.GlobalContext, fc core.FileContext, qn string, tparams map[string]bool) *model.CodeElement {
	if qn == "" {
		return nil
	}
	// 模板类型参数不是真实类型依赖，不能绑定到其它文件的同名 typedef。
	if tparams[helper.BaseTypeName(qn)] {
		return nil
	}
	// 本文件内定义优先，避免跨文件同名 QN（多个样例各自定义 Color/Node/Widget）
	// 命中其它文件的类型。
	if entry, ok := fc.FindByQualifiedName(qn); ok {
		switch entry.Element.Kind {
		case model.Class, model.Struct, model.Enum, model.Type:
			return entry.Element
		}
	}
	if entry, ok := gc.FindByQualifiedName(qn); ok {
		if helper.IsTypeVariable(qn) && entry.Element.Path != fc.FilePath() {
			return nil
		}
		switch entry.Element.Kind {
		case model.Class, model.Struct, model.Enum, model.Type:
			return entry.Element
		}
	}
	return nil
}
