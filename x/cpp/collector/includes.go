package collector

import (
	"regexp"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (c *Collector) walkIncludes(node coreast.Node, fCtx core.FileContext) {
	if node == nil {
		return
	}
	if node.Kind() == "preproc_include" {
		if !c.inDeadZone(fCtx.FilePath(), node) {
			c.handleInclude(node, fCtx)
		}
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		c.walkIncludes(node.Child(i), fCtx)
	}
}

// handleInclude 将 #include 登记为文件级导入。
// 项目内 "foo.h" → File 元素；系统 <stdio.h> → 外部符号（cpp.include.is_system=true）。
func (c *Collector) handleInclude(node coreast.Node, fCtx core.FileContext) {
	pathNode := node.ChildByFieldName("path")
	if pathNode == nil {
		return
	}
	raw := helper.GetNodeContent(pathNode, *fCtx.SourceBytes())
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "<")
	raw = strings.TrimSuffix(raw, ">")
	raw = strings.TrimPrefix(raw, "\"")
	raw = strings.TrimSuffix(raw, "\"")
	if raw == "" {
		return
	}
	// Windows 风格反斜杠统一为 '/'，使 RawImportPath 与项目内路径（统一 '/'
	// 分隔）在同一规范下参与精确/后缀/相对匹配。
	raw = helper.NormalizePathSeparators(raw)
	isSystem := pathNode.Kind() == "system_lib_string"
	alias := raw
	if i := strings.LastIndexAny(raw, "/\\"); i >= 0 {
		alias = raw[i+1:]
	}
	info := &core.ImportInfo{
		Kind:          model.File,
		Alias:         alias,
		RawImportPath: raw,
		Location:      helper.ExtractLocation(node, fCtx.FilePath()),
	}
	info.SetAttr(constants.ImportAttrIsSystem, isSystem)
	fCtx.AddImport(alias, info)
}

// moduleDirectiveRe 匹配 C++20 模块声明/导入（tree-sitter 不识别，按源码文本判定）。
var moduleDirectiveRe = regexp.MustCompile(`^(?:export[ \t]+)?(import|module)\b[ \t]*(.*)$`)

// moduleNameRe 校验具名模块名（a.b.c / a:b），避免把 `module = 1;` 这类同名变量误判。
var moduleNameRe = regexp.MustCompile(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*(?::[A-Za-z_]\w*)?$`)

// friendClassDeclRe 从被降级解析为 declaration 的友元类声明文本中提取目标类型
// （`friend class a::b::C;` → `a::b::C`）。语法错误/宏污染下 tree-sitter 会把它
// 解析成普通 declaration，需按文本兜底识别，避免产出幻影 VARIABLE。
var friendClassDeclRe = regexp.MustCompile(`^friend\s*(?:class|struct)\s+([A-Za-z_]\w*(?:::[A-Za-z_]\w*)*)`)

// friendClassTypeFromText 从友元类声明文本中提取目标类型；非 `friend class/struct X`
// 形态（如友元函数）返回空串。
func friendClassTypeFromText(text string) string {
	if m := friendClassDeclRe.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		return m[1]
	}
	return ""
}

// macroStatementDeclRe 匹配「宏语句 + 宏调用」被 tree-sitter 误解析为声明的文本形态：
// 全大写宏名后紧跟另一个全大写宏调用 `MACRO_A MACRO_B(...)`。两行之间可能夹着
// 行尾续行符 `\`（宏定义体内）。
var macroStatementDeclRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*\s*\\?\s*[A-Z][A-Z0-9_]*\s*\(`)

// isMacroStatementDeclaration 判断 declaration 是否实为两条宏语句（无类型/声明符语义）。
// 典型：`CGRAPH_FUNCTION_BEGIN` 换行后 `CGRAPH_ASSERT_NOT_NULL(x)`，tree-sitter 会把
// 前者当类型、后者当声明符，产出幻影 VARIABLE 并派生错误的 TYPE_ARG。
func isMacroStatementDeclaration(node coreast.Node, src []byte) bool {
	if node.Kind() != "declaration" {
		return false
	}
	return macroStatementDeclRe.MatchString(strings.TrimSpace(helper.GetNodeContent(node, src)))
}

// handleModuleDirective 拦截顶层 C++20 module/import 指令：
//   - `export module foo;` / `module foo;`：不产元素，模块名记到 File 的 Mores；
//   - `module;` / `module :private;`：全局/私有模块片段，无名称，直接忽略；
//   - `import foo;` / `import <vector>;` / `import "foo.h";` / `export import foo;`：
//     不产伪 VARIABLE，合成文件级 Import（cpp.import.is_module=true）。
//
// 返回 true 表示节点已被消费，调用方不再下钻。
func (c *Collector) handleModuleDirective(node coreast.Node, fCtx core.FileContext) bool {
	if node == nil || node.Parent() == nil || node.Parent().Kind() != "translation_unit" {
		return false
	}
	switch node.Kind() {
	case "declaration", "expression_statement", "labeled_statement":
	default:
		return false
	}
	src := *fCtx.SourceBytes()
	text := strings.TrimSpace(helper.GetNodeContent(node, src))
	m := moduleDirectiveRe.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	kw := m[1]
	rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), ";"))
	isExport := strings.HasPrefix(text, "export")

	if kw == "module" {
		// 全局模块片段（module;）与私有模块片段（module :private;）无模块名。
		if rest == "" || strings.HasPrefix(rest, ":") {
			if entry, ok := fCtx.FindByQualifiedName(fCtx.FilePath()); ok {
				mores := entry.Element.GetMores()
				if rest == "" {
					mores[constants.ModuleHasGlobalFragment] = true
				} else {
					mores[constants.ModuleHasPrivateFragment] = true
				}
			}
			return true
		}
		// 非模块名形态（如 `module = 1;` 的同名变量）不当作模块声明。
		if !moduleNameRe.MatchString(rest) {
			return false
		}
		if entry, ok := fCtx.FindByQualifiedName(fCtx.FilePath()); ok {
			mores := entry.Element.GetMores()
			mores[constants.ModuleName] = rest
			if isExport {
				mores[constants.ModuleIsExport] = true
			}
		}
		return true
	}

	// import：区分头文件单元（<...> / "..."）与具名模块。
	name, isSystem := "", false
	switch {
	case strings.HasPrefix(rest, "<") && strings.HasSuffix(rest, ">"):
		name, isSystem = strings.TrimSpace(rest[1:len(rest)-1]), true
	case strings.HasPrefix(rest, `"`) && strings.HasSuffix(rest, `"`):
		name = strings.TrimSpace(rest[1 : len(rest)-1])
	case strings.HasPrefix(rest, ":") && moduleNameRe.MatchString("m"+rest):
		// 模块分区导入（import :part;）。
		name = rest
	case moduleNameRe.MatchString(rest):
		name = rest
	default:
		// 非模块导入形态（如 `import(x);` 的同名函数调用），按普通语句处理。
		return false
	}
	if name == "" {
		return true
	}
	alias := name
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		alias = name[i+1:]
	}
	info := &core.ImportInfo{
		Kind:          model.File,
		Alias:         alias,
		RawImportPath: name,
		Location:      helper.ExtractLocation(node, fCtx.FilePath()),
	}
	info.SetAttr(constants.ImportAttrIsModule, true)
	info.SetAttr(constants.ImportAttrIsSystem, isSystem)
	if isExport {
		info.SetAttr(constants.ImportAttrIsExport, true)
	}
	fCtx.AddImport(alias, info)
	return true
}

// collectBasicDefinitions 递归收集定义。
