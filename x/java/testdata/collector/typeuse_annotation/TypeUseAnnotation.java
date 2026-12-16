package com.example.collector.typeuse_annotation;

import java.util.Map;

/**
 * 回归四类 enricher（字段/变量/方法返回/注解元素返回）的 type-use 注解剥离。
 *
 * 背景：type-use 注解（@Nullable）可能出现在类型前（`@Nullable String`）、
 * 限定名中间（`Foo.Model.@Nullable Kind`）、泛型实参内（`Map<String, @Nullable Object>`）
 * 与数组维度上（`float @Nullable[]`）。修复前这些注解会泄漏进 raw_type /
 * return_type / type_with_qn / return_type_with_qn，使后者不是合法 QN，
 * 破坏下游返回类型与接收者类型解析。修复后类型文本应剥净注解并归一化数组维度。
 */
public class TypeUseAnnotation {

    // 字段：类型前注解 + 泛型实参内注解
    private @Nullable String name;
    private Map<String, @Nullable Object> map;

    // 方法返回类型：类型前 / 限定名中间 / 数组维度
    public @Nullable Foo method() { return null; }
    public Foo.Model.@Nullable Kind kindMethod() { return null; }
    public float @Nullable[] arrMethod() { return null; }

    // 局部变量 / 参数：类型前注解、泛型实参内注解、数组维度注解
    public void locals(@Nullable Foo param, Map<String, @Nullable Object> m) {
        @Nullable Foo foo = null;
        Map<String, @Nullable Object> x = null;
        byte @Nullable [] bytes = null;
        float @Nullable[] arr = null;
    }

    public static class Foo {
        public static class Model {
            public enum Kind { A }
        }
    }
}

@interface Nullable {
    // 注解元素返回类型：类型前注解
    @Nullable String value();
}
