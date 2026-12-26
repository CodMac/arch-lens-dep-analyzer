package com.example.rel.typeres;

/**
 * 覆盖「类型变量上界」：T extends Base.Inner 时，T 上调用 Inner 的方法。
 * 当前实现不推断类型变量上界（已知边界，用于固定行为）。
 */
public class GenericBound<T extends Base.Inner> {

    private T value;

    int useBound() {
        return value.hello();
    }

    <U extends Base.Inner> int useMethodBound(U u) {
        return u.hello();
    }
}
