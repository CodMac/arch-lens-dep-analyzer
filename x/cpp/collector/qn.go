package collector

import (
	"fmt"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// =============================================================================
// QN 计算
// =============================================================================

// assignQN 计算元素 QualifiedName（含声明器限定名与函数签名）。
func (c *Collector) assignQN(it *identified, currentQN string, occurrences map[string]int, src []byte) {
	elem := it.elem

	// 限定声明器（out-of-line 定义/类外变量）：相对限定名按当前命名空间补全前缀。
	if it.declNode != nil {
		if full, ok := declarator.FullName(it.declNode, src); ok && strings.Contains(full, helper.QNSep) {
			resolved := resolveRelativeQN(full, currentQN)
			elem.QualifiedName = resolved + it.sig
			it.parentQN = helper.PkgOf(resolved)
			// Name 只取最后一段（类外定义 Widget::~Widget 的 Name 应为 ~Widget），
			// 否则构造/析构/运算符等按名称判定的语义会失效。
			if parts := helper.SplitQN(resolved); len(parts) > 0 {
				elem.Name = parts[len(parts)-1]
			}
			return
		}
	}
	// 类外定义的嵌套类型（`class channel_operation::handler_work_base {...}`）：
	// 相对限定名按当前命名空间补全前缀，Name 已取末段。
	if it.relQN != "" {
		resolved := resolveRelativeQN(it.relQN, currentQN)
		elem.QualifiedName = resolved
		it.parentQN = helper.PkgOf(resolved)
		return
	}

	// 宏没有作用域语义：QN 固定为裸宏名（qn-format.md §8.1），
	// 即使定义在 namespace/函数体内也不加前缀，ParentQN 留空。
	if elem.Kind == model.Macro {
		it.parentQN = ""
		occurrences[elem.Name]++
		if n := occurrences[elem.Name]; n > 1 {
			elem.QualifiedName = fmt.Sprintf("%s$%d", elem.Name, n)
		} else {
			elem.QualifiedName = elem.Name
		}
		return
	}

	it.parentQN = currentQN

	// 函数/方法的消歧序号必须插在参数列表之前（apply$2(int,int)），
	// 否则 QN 不再以参数列表结尾，会被误判为缺参数列表。
	// 因此计数键用「名+签名」，序号只加在名字上。
	name, suffix := elem.Name, ""
	if isFunctionKind(elem.Kind) {
		suffix = it.sig
	}

	// 声明与定义共享同一 QN：声明不参与同名重复计数，
	// 否则同文件的 `int f(int); int f(int){}` 会被消歧成 f(int) / f(int)$2。
	if it.isDecl {
		elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name+suffix)
		return
	}

	switch elem.Kind {
	case model.Namespace:
		// namespace 可重开：同名即同一实体，不参与 `$N` 消歧。
		// 否则重开块被消歧为 `ns$2`，其下所有子元素 QN 前缀随之变形，
		// 导致 `ns::T` 引用解析不到 `ns$2::T`、跨重开块的声明/定义无法配对。
		elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name)
		return
	case model.Lambda, model.ScopeBlock:
		// Lambda/ScopeBlock 的 `$N` 是「同容器第 N 个 lambda/block」的序号，
		// 与普通同名元素（如名为 `block` 的变量）无关，故用独立计数键，
		// 避免变量 `block` 把作用域块挤成 `block$2`。
		key := "#" + elem.Name
		occurrences[key]++
		name = fmt.Sprintf("%s$%d", elem.Name, occurrences[key])
	default:
		// 消歧键含 Kind：QN+Kind 才是元素身份，跨 Kind 同名（C 的 struct tag 与
		// typedef 别名 `typedef struct X {...} X;`）不应触发 `$N`，否则 STRUCT 被
		// 挤成 `X$2`，下游 EXTEND/成员解析错指 typedef。
		key := name + suffix + "|" + string(elem.Kind)
		occurrences[key]++
		if occurrences[key] > 1 {
			name = fmt.Sprintf("%s$%d", name, occurrences[key])
		}
	}
	elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name+suffix)
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}
