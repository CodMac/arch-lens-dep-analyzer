package collector

import (
	"fmt"
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

func (c *Collector) refineVariableScopes(fCtx core.FileContext) {
	// 获取所有已注册的 block，用于后续比对。
	// 短名表按名字索引，名为 "block" 的普通变量也会命中，必须按 Kind 过滤，
	// 否则变量可能被重定位到自身形成 ParentQN 自环。
	allBlocks, _ := fCtx.FindByShortName("block")
	var blocks []*core.DefinitionEntry
	for _, b := range allBlocks {
		if b.Element.Kind == model.ScopeBlock {
			blocks = append(blocks, b)
		}
	}
	if len(blocks) == 0 {
		return
	}

	// 重新挂载后按「新父级 + 名字」重新编号：同名变量只有在最终同处一个作用域时
	// 才加 $N（如两个 switch 分支的 case X d 同属外层 block），而不同作用域的同名变量
	// （两个 catch 的 e 分属各自 block）保持裸名。直接沿用挂载前的 $N 会把临时消歧
	// 后缀带进最终 QN（catch block$3.e$2），直接丢弃后缀又会让同作用域的 switch
	// 模式变量坍缩成同一 QN（重复 CONTAIN + 元素丢失）。
	newOccurrences := make(map[string]int)
	rebuild := func(entry *core.DefinitionEntry, newParent string) {
		key := newParent + "|" + entry.Element.Name
		newOccurrences[key]++
		local := entry.Element.Name
		if newOccurrences[key] > 1 {
			local = fmt.Sprintf("%s$%d", entry.Element.Name, newOccurrences[key])
		}
		entry.ParentQN = newParent
		entry.Element.QualifiedName = c.resolver.BuildQualifiedName(newParent, local)
	}

	for _, entry := range fCtx.Definitions() {
		// 仅针对变量进行作用域修正
		if entry.Element.Kind != model.Variable {
			continue
		}

		// 1. 向上寻找最近的逻辑容器 (try/for/if/catch)
		containerNode := c.findNearestBlockParent(entry.Node)
		if containerNode == nil {
			continue
		}

		// 2. 遍历容器的子节点，寻找该变量逻辑上所属的 block 节点。
		// tree-sitter 中 if/else 是同一 if_statement 下的两个 block 子节点（else 无独立节点），
		// 因此不能固定匹配第一个 block（否则 else 块变量被误挂到 if 体块）。
		// 策略：优先选「包含变量声明行」的 block（最内层）；若无 block 包含变量行
		// （try-with-resources 资源变量/catch 参数/for 头变量/instanceof 模式变量，声明在块外），
		// 回退到第一个 block 子节点，保持原有行为不回归。
		varRow := -1
		if entry.Element.Location != nil {
			varRow = entry.Element.Location.StartLine
		}
		// 3. 在容器范围内找「包含变量声明行」的最内层 block。
		// 不能只看容器的直接子 block：switch 箭头规则（case X -> { ... }）等
		// 块嵌套在容器内部的更深层，若统一挂到容器的直接子块（如外层 if 体块），
		// 多个 case 的局部同名变量会坍缩成同一 QN（重复 CONTAIN 且元素丢失）。
		cStart, cEnd := int(containerNode.StartPoint().Row)+1, int(containerNode.EndPoint().Row)+1
		var best *core.DefinitionEntry
		bestSpan := 1 << 30
		// 头部变量回退挂载的语句体块必须按语法字段精确选择（body/consequence），
		// 不能取「容器内第一个 block」：try 的 catch/finally 块、if 的 else 块也会
		// 落在容器范围内，取错会把资源/pattern 变量挂到不该出现的作用域，
		// 使 else/finally 中的同名引用错误命中。
		preferredBody := statementBodyBlockNode(containerNode)
		strictBody := containerNode.Kind() == "if_statement"
		var fallback *core.DefinitionEntry
		for _, bDef := range blocks {
			loc := bDef.Element.Location
			if loc == nil {
				continue
			}
			if loc.StartLine < cStart || loc.EndLine > cEnd {
				continue
			}
			if preferredBody != nil {
				if bDef.Node != nil && bDef.Node.Equal(preferredBody) {
					fallback = bDef
				}
			} else if !strictBody && fallback == nil {
				fallback = bDef
			}
			if varRow >= 0 && varRow >= loc.StartLine && varRow <= loc.EndLine {
				if span := loc.EndLine - loc.StartLine; span < bestSpan {
					bestSpan, best = span, bDef
				}
			}
		}
		if best != nil {
			// 4. 变量声明行落在该 block 内：重定位到最内层包含它的 block。
			rebuild(entry, best.Element.QualifiedName)
			continue
		}

		// 5. 无 block 包含变量声明行：回退到语句体 block
		// （try-with-resources/catch/for 头/instanceof/while/do 条件模式变量）
		if fallback != nil {
			// 头部声明的变量作用域是「整个语句」（含初始化/条件/更新），但回退块
			// 的 Location 原本只覆盖语句体。若不把块区间前移到语句头，语句头部对
			// 该变量的引用/初始化动作在 GetBestElement 中找不到块，会退化为外层
			// 方法乃至同名方法（`for (int length = ...; length > 0; ...)` 误解析到
			// 其它类的 length()）。末尾保持语句体末行：if 的 then 体块不应把
			// pattern 变量泄漏进 else 块。
			//
			// 例外：
			//   - enhanced-for 的循环变量作用域仅限循环体（不含 iterable 表达式），
			//     不能把块起始行前移到 for 头，否则 `for (String s : s)` 中
			//     iterable 的 s 会被误解析为循环变量。
			//   - do-while 的 pattern 变量声明在尾部条件、位于循环体之后，块末端
			//     需后移到条件末行，否则条件中的引用落在块外。
			if loc := fallback.Element.Location; loc != nil {
				if containerNode.Kind() != "enhanced_for_statement" {
					fStart := int(containerNode.StartPoint().Row) + 1
					if fStart < loc.StartLine {
						loc.StartLine = fStart
						loc.StartColumn = int(containerNode.StartPoint().Column)
					}
				}
				if containerNode.Kind() == "do_statement" {
					fEnd := int(containerNode.EndPoint().Row) + 1
					if fEnd > loc.EndLine {
						loc.EndLine = fEnd
						loc.EndColumn = int(containerNode.EndPoint().Column)
					}
				}
			}
			rebuild(entry, fallback.Element.QualifiedName)
		}
	}
}
