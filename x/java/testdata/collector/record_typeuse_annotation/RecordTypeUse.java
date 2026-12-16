package com.example.collector.record_typeuse_annotation;

/**
 * 回归 record 组件类型上的 type-use 注解剥离：
 * type-use 注解（@Nullable 出现在类型前、限定名中间、数组维度上）此前会泄漏进
 * 组件字段 raw_type、访问器签名与规范构造器参数 QN。修复后类型文本应被剥离注解
 * 并归一化数组维度空白（float @Nullable[] -> float[]）。
 */
public class RecordTypeUse {
    public record Holder(
        @Nullable String name,
        com.example.collector.record_typeuse_annotation.Model.@Nullable Kind kind,
        float @Nullable[] values) {}

    public static class Model {
        public enum Kind { A }
    }
}

@interface Nullable {}
