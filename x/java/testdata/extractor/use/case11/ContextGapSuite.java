package com.example.rel.use.case11;

/**
 * 覆盖 id_atom 上下文白名单曾漏掉的语句位置：这些位置上的裸标识符同样是
 * 变量/字段/枚举常量引用，缺少上下文会被静默丢弃或错误解析为外部裸名。
 */
public class ContextGapSuite extends Base {

    enum Color { RED, GREEN }

    static class Dep {
        Dep() {}
        Dep(Object a) {}
        static Dep make(Object a) { return new Dep(); }
    }

    static final Dep A = new Dep();
    // 字段初始化器：构造器实参 / 直接引用 / 静态方法实参 / 方法接收者
    static final Dep B = new Dep(A);
    static final Object C = A;
    static final Dep D = Dep.make(A);
    static final int E = A.hashCode();
    static final String NAME = "n";

    // 显式构造调用实参
    ContextGapSuite(Object a) {
        super(a);
    }

    // throw 语句中的实参
    void throwArg(Throwable e) {
        throw new RuntimeException("x", e);
    }

    // assert 条件与断言消息
    void assertArg(boolean flag, Object a) {
        assert flag : a;
    }

    // switch 分支标签中的裸枚举常量（冒号形态）
    String colon(Color c) {
        switch (c) {
            case RED: return "r";
            case GREEN: return "g";
            default: return "x";
        }
    }

    // switch 分支标签中的裸枚举常量（箭头形态）
    String arrow(Color c) {
        return switch (c) {
            case RED -> "r";
            default -> "x";
        };
    }

    // 注解实参中的常量引用
    @SuppressWarnings(NAME)
    void annotated() {
    }
}
