// Package derived 从动作关系推导 C/C++ 的派生关系。
// 目前实现 CAPTURE：Lambda 对作用域外局部变量的使用/赋值即闭包捕获。
package derived

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// Captures 从 Lambda 的 USE/ASSIGN 推导 CAPTURE 关系：
// 目标为 Lambda 作用域之外的局部变量（非字段/枚举常量/外部符号）即为闭包捕获。
func Captures(actionRels []*model.DependencyRelation) []*model.DependencyRelation {
	var out []*model.DependencyRelation
	seen := make(map[string]bool)
	for _, r := range actionRels {
		if r.Source == nil || r.Target == nil || r.Source.Kind != model.Lambda {
			continue
		}
		if r.Type != model.Use && r.Type != model.Assign {
			continue
		}
		if r.Target.Kind != model.Variable || r.Target.IsFormExternal {
			continue
		}
		// 目标位于 Lambda 自身作用域内（参数/局部变量）则非捕获。
		if strings.HasPrefix(r.Target.QualifiedName, r.Source.QualifiedName+helper.QNSep) {
			continue
		}
		key := r.Source.QualifiedName + "->" + r.Target.QualifiedName
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, &model.DependencyRelation{
			Type:     model.Capture,
			Source:   r.Source,
			Target:   r.Target,
			Location: r.Location,
			Mores:    map[string]interface{}{constants.RelRawText: r.Target.Name},
		})
	}
	return out
}
