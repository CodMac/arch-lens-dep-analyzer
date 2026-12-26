package com.example.rel.typeres;

import java.util.List;
import java.util.function.Supplier;

/**
 * 覆盖「继承成员类型」在各类类型引用位置的解析：
 * 字段声明、局部变量、方法返回、cast、new、instanceof、throws、静态访问、
 * 点分嵌套、以及 switch 的四种选择器（变量/字段/方法调用/强转）。
 */
public class Sub extends Base {

    private Inner inner;              // 字段类型：继承的成员类型（简单名）
    private Kind kind;                // 字段类型：继承的枚举
    private Inner.Deep deep;          // 点分嵌套：继承成员类型 + 再嵌套
    private Inner[] arr;              // 数组元素类型：继承成员类型
    private List<Inner> list;         // 泛型实参：继承成员类型

    public Kind getKind() {           // 返回类型：继承的成员类型
        return kind;
    }

    private Inner makeInner() {       // 返回类型 + new
        return new Inner();
    }

    public int useField() {
        return inner.hello();         // 字段接收者
    }

    public int useLocal() {
        Inner local = inner;          // 局部变量类型
        return local.hello();
    }

    public int useStaticNested() {
        return Inner.sstatic();       // 继承嵌套类型的静态方法
    }

    public int useConst() {
        return Inner.CONST;           // 继承嵌套类型的静态常量
    }

    public int useNew() {
        return new Inner().hello();   // new 表达式 + 链式调用
    }

    public int useCastExpr(Object o) {
        return ((Inner) o).hello();   // 强转表达式 + 链式调用
    }

    public boolean useInstanceOf(Object o) {
        return o instanceof Inner;    // instanceof 类型
    }

    public int useChainedReturn() {
        return makeInner().hello();   // 方法返回类型作为链式接收者
    }

    public int useDottedNested() {
        return deep.deep();           // 点分嵌套接收者
    }

    public int useArrayElement() {
        return arr[0].hello();        // 数组元素接收者
    }

    public int useGenericElement() {
        return list.get(0).hello();   // 泛型元素接收者
    }

    public void takeInner(Inner value) {   // 形参类型：继承的成员类型
        value.hello();
    }

    public int useQualifiedNew() {
        return new com.example.rel.typeres.Base.Inner().hello(); // 全限定嵌套类型 + 链式调用
    }

    public Class<?> useClassLiteral() {
        return Inner.class;           // 继承嵌套类型的类字面量
    }

    public Supplier<Inner> useMethodRef() {
        return Inner::new;            // 继承嵌套类型的方法引用
    }

    public int useCatch() {
        try {
            useThrows();
        } catch (NestedException e) { // catch 继承嵌套异常
            return e.hashCode();
        }
        return 0;
    }

    public void useThrows() throws NestedException {   // throws 继承嵌套异常
        throw new NestedException();                   // new + throw
    }

    public String switchVariable() {
        Kind k = kind;
        switch (k) {
            case A:
                return "a";
            case B:
                return "b";
            default:
                return "?";
        }
    }

    public String switchField() {
        switch (kind) {
            case B:
                return "b";
            case C:
                return "c";
            default:
                return "?";
        }
    }

    public String switchMethod() {
        switch (getKind()) {
            case C:
                return "c";
            case A:
                return "a";
            default:
                return "?";
        }
    }

    public String switchCast(Object o) {
        switch ((Kind) o) {
            case A:
                return "a";
            case C:
                return "c";
            default:
                return "?";
        }
    }
}
