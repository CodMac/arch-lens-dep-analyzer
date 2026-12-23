package com.example.rel.genchain;

/**
 * 泛型接收者类型参数具体化矩阵：接收者来源 × 类型参数位置 × 声明位置。
 *
 * 覆盖：
 * - 接收者：变量/参数、成员字段（含外部静态字段）、new、强转、方法返回、this。
 * - 类型参数：首位 <T>、次位 <A,B>、泛型包装返回 Wrapper<T>、数组返回 T[]。
 * - 声明位置：直接父类、多级继承、接口、接口继承、继承字段。
 *
 * 每个方法都以 `.address`（Dest 的字段）作为最终目标，断言其不被错归为方法。
 */
public class GenericChainMatrix {

    static class Dest {
        String address;
    }

    static class Wrapper<U> {
        U inner() {
            return null;
        }
    }

    static class Box<T> {
        T value;

        T get() {
            return value;
        }

        T[] all() {
            return null;
        }

        Wrapper<T> wrap() {
            return null;
        }
    }

    static class Pair<A, B> {
        B second;

        B second() {
            return second;
        }
    }

    static class BaseBox<T> {
        T value;

        T get() {
            return value;
        }
    }

    static class DestBox extends BaseBox<Dest> {
    }

    static class Mid<U> extends BaseBox<U> {
    }

    static class Leaf extends Mid<Dest> {
    }

    interface Provider<T> {
        T get();
    }

    interface SubProvider extends Provider<Dest> {
    }

    abstract static class ProviderImpl implements SubProvider {
    }

    static class ThisSub extends BaseBox<Dest> {
        void fromThis() {
            this.value.address = "this-field";
            this.get().address = "this-method";
        }
    }

    static Box<Dest> BOX;

    void varFirst(Box<Dest> b) {
        b.get().address = "var-first";
    }

    void varSecond(Pair<String, Dest> p) {
        p.second().address = "var-second";
    }

    void varWrap(Box<Dest> b) {
        b.wrap().inner().address = "var-wrap";
    }

    void varArray(Box<Dest> b) {
        b.all()[0].address = "var-array";
    }

    void inherit(DestBox b) {
        b.get().address = "inherit";
    }

    void inheritField(DestBox b) {
        b.value.address = "inherit-field";
    }

    void inheritMulti(Leaf l) {
        l.get().address = "inherit-multi";
    }

    void iface(ProviderImpl p) {
        p.get().address = "iface";
    }

    void varWildcard(Box<? extends Dest> b) {
        b.get().address = "var-wildcard";
    }

    void staticField() {
        BOX.get().address = "static-field";
    }

    void newExpr() {
        new Box<Dest>().get().address = "new-expr";
    }

    void newPair() {
        new Pair<String, Dest>().second().address = "new-pair";
    }

    void newInherit() {
        new DestBox().get().address = "new-inherit";
    }

    void castExpr(Object o) {
        ((Box<Dest>) o).get().address = "cast";
    }

    Box<Dest> getBox() {
        return null;
    }

    void methodChain() {
        getBox().get().address = "method-chain";
    }

    Pair<String, Dest> getPair() {
        return null;
    }

    void methodPairChain() {
        getPair().second().address = "method-pair-chain";
    }
}
