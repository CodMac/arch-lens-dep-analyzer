// Package linker 实现 Java 语言 core.Linker 接口：
// 构建 Java 特有的拓扑树（Package->SubPackage、Package->File、File->TopLevel 元素），
// 全部以 Contain 关系产出并全局去重。
package linker

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// Linker 实现 core.Linker。
type Linker struct{}

// New 创建 Java Linker。
func New() *Linker {
	return &Linker{}
}

// LinkHierarchy 构建 Java 拓扑树：
// 1. Package -> SubPackage (例如 com -> com.example)
// 2. Package -> File (例如 com.example -> Main.java)
// 3. File -> TopLevelClass (例如 Main.java -> com.example.Main)
// 注意：GlobalContext 内部自加锁，此处通过快照遍历，不持有任何锁。
func (l *Linker) LinkHierarchy(gc core.GlobalContext) []*model.DependencyRelation {
	// 使用统一 CONTAIN 身份键（源/目标 Kind+QN）全局去重。
	rels := model.NewRelationSet()

	for _, fCtx := range gc.FileContexts() {
		// --- 1. 处理 Package 层级 ---
		// 默认包（无 package 声明）用哨兵 QN 归属，与 Collector 的 NamespaceQN 一致。
		pkgName := helper.PackageNameOf(fCtx)
		if pkgName == "" {
			pkgName = constants.DefaultPackageQN
		}
		// A. Package -> File
		l.addRel(rels, model.Package, pkgName, model.File, fCtx.FilePath())

		// B. Package -> SubPackage (递归拆解包名)
		// 如 "com.example.util" -> "com", "com.example", "com.example.util"
		parts := strings.Split(pkgName, ".")
		for i := len(parts) - 1; i > 0; i-- {
			parentPkg := strings.Join(parts[:i], ".")
			subPkg := strings.Join(parts[:i+1], ".")
			l.addRel(rels, model.Package, parentPkg, model.Package, subPkg)
		}

		// --- 2. 处理 File -> TopLevelElements ---
		// 遍历该文件中的所有定义
		for _, entry := range fCtx.Definitions() {
			// FILE 元素自身 ParentQN 为空（见 Collector.initFileElem），会被下面的
			// isTopLevel 判定误认为顶级元素，产出 File -> File 自环。文件节点不是
			// 自身的子元素，直接跳过。
			if entry.Element.Kind == model.File {
				continue
			}
			// 逻辑：只有当一个元素的父级是包（或者是空的顶级元素）时，它才直接挂在文件节点下
			// 这样可以避免方法、内部类也平铺在文件下
			isTopLevel := entry.ParentQN == "" || entry.ParentQN == pkgName

			if isTopLevel {
				l.addRel(rels, model.File, fCtx.FilePath(), entry.Element.Kind, entry.Element.QualifiedName)
			}
		}
	}

	return rels.List()
}

// addRel 生成 CONTAIN 关系并按统一身份键去重（已存在则跳过）。
func (l *Linker) addRel(rels *model.RelationSet, srcKind model.ElementKind, srcQN string, tgtKind model.ElementKind, tgtQN string) {
	key := model.ContainKey(srcKind, srcQN, tgtKind, tgtQN)
	rels.Put(key, &model.DependencyRelation{
		Type: model.Contain,
		Source: &model.CodeElement{
			Kind:          srcKind,
			QualifiedName: srcQN,
			IsFormSource:  true,
		},
		Target: &model.CodeElement{
			Kind:          tgtKind,
			QualifiedName: tgtQN,
			IsFormSource:  true,
		},
	})
}
