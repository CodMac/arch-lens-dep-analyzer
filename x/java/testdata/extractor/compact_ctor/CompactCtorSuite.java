package com.example.rel.compact_ctor;

// Record 紧凑构造器（compact constructor）体内动作关系回归用例。
// 缺陷：determinePreciseSource 的 block 分支只认 class_body 父节点（实例初始化块），
// 未覆盖 compact_constructor_declaration 父节点，导致紧凑构造器体内的赋值/引用
// 一路越过 record 的 class_body 返回 nil，动作关系全部静默丢失。
// 修复后，紧凑构造器体被 Collector 注册为 RecordQN.block$1（ScopeBlock），
// 体内的 ASSIGN/USE 以该 block 为 Source 产出。
public record CompactCtorSuite(String name, int age) {

    public CompactCtorSuite {
        // 对组件字段做非空归一化赋值：LHS 产 ASSIGN，RHS 多次引用产 USE（多重性）。
        name = name != null ? name.trim() : "";
        // 组件字段的另一处赋值，确保 ASSIGN 语义稳定。
        age = age < 0 ? 0 : age;
    }
}
