package com.example.rel.ctorarg;

import com.example.rel.ctorarg.a.Model;

/**
 * 覆盖：实参为 `new X(...)` 且 X 的简单名与另一个类型同名时的重载消歧。
 * 两个构造器参数分别以全限定名书写（b.Model / a.Model，简单名都是 Model）；
 * `new Model()` 经单类型导入指向 a.Model，因此 this(...) 与 new Delegating(...)
 * 都必须命中 `Delegating(com.example.rel.ctorarg.a.Model)`，而不是先声明的 b.Model 重载。
 */
public class Delegating {

    private final Object value;

    public Delegating(com.example.rel.ctorarg.b.Model model) {
        this.value = model;
    }

    public Delegating(com.example.rel.ctorarg.a.Model model) {
        this.value = model;
    }

    public Delegating() {
        this(new Model());
    }

    public static Delegating create() {
        return new Delegating(new Model());
    }

    public static void take(com.example.rel.ctorarg.a.Model model) {}

    public static void take(com.example.rel.ctorarg.b.Model model) {}

    public static void useCast(Object o) {
        take((Model) o); // 强转实参：Model -> a.Model
    }

    public static void takeArray(com.example.rel.ctorarg.a.Model[] models) {}

    public static void takeArray(com.example.rel.ctorarg.b.Model[] models) {}

    public static void useArray() {
        takeArray(new Model[0]); // 数组创建实参：Model[] -> a.Model[]
    }
}
