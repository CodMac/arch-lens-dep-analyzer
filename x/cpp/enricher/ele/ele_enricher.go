// Package ele 提供 C/C++ 代码元素的元数据增强能力：
// 在 Collector 完成基础元素收集后，为每个定义填充签名、修饰符、模板、
// 存储类、展示字段等语言特化属性。
package ele

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
)

// Enricher 为单个文件的全部元素填充元数据。
type Enricher struct {
	fCtx core.FileContext
}

// New 创建元素元数据增强器。
func New(fCtx core.FileContext) *Enricher { return &Enricher{fCtx: fCtx} }

// Metadata 为文件内全部定义填充元数据。
func (e *Enricher) Metadata() { e.enrichMetadata(e.fCtx) }

func (e *Enricher) enrichMetadata(fCtx core.FileContext) {
	src := *fCtx.SourceBytes()
	for _, entry := range fCtx.Definitions() {
		elem, node := entry.Element, entry.Node
		if node == nil {
			continue
		}
		mores := elem.GetMores()

		// 通用：可见性
		// （命名空间在 fillDisplayFields 阶段按展示层 NamespaceQN 写入；
		//  条件编译分支在 collectBasicDefinitions 注册时记录，此时条件栈已全部弹出）
		if vis := visibilityOf(node, src); vis != "" {
			mores[constants.Visibility] = vis
		}
		// extern "C" { ... } 内的元素记录链接规范。
		if lang := linkageOf(node, src); lang != "" {
			mores[constants.Linkage] = lang
		}

		switch elem.Kind {
		case model.File:
			mores[constants.FileRawLOC] = len(strings.Split(string(src), "\n"))
			mores[constants.FileLOC] = countEffectiveLOC(src)
		case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
			// 函数指针字段的可调用方法槽不是真实函数声明，跳过函数元数据采集。
			if slot, _ := mores[constants.MethodIsFunctionPointerSlot].(bool); slot {
				break
			}
			e.enrichFunction(elem, node, src)
		case model.Variable:
			e.enrichVariable(elem, node, src)
			e.linkLambdaInitializer(elem, entry, fCtx, src)
		case model.Field:
			e.enrichField(elem, node, src)
			e.linkLambdaInitializer(elem, entry, fCtx, src)
		case model.Lambda:
			e.enrichLambda(elem, node, src)
		case model.Struct:
			e.enrichStruct(elem, node, src)
		case model.Class:
			e.enrichClass(elem, node, src)
		case model.Enum:
			e.enrichEnum(elem, node, src)
		case model.EnumConstant:
			if v := enumConstantValue(node, src); v != "" {
				mores[constants.EnumConstantValue] = v
			}
		case model.Type:
			e.enrichType(elem, node, src)
		case model.Namespace:
			if declarator.CountChildToken(node, "inline") > 0 {
				mores[constants.NamespaceIsInline] = true
			}
		}
	}
}
