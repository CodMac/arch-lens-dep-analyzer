package com.example.rel.genericret;

/**
 * 覆盖：接收者带具体泛型实参时，方法返回类型为容器类型参数的具体化。
 * `Pair<String, Dest>.second()` 返回 B -> Dest；`Box<Dest>.get()` 返回 T -> Dest。
 * 赋值/读取 `....address` 必须落到 Dest.address，而不是退化为方法 second()/get()。
 */
public class GenericReturnSubst {

    static class Box<T> {
        T value;

        T get() {
            return value;
        }
    }

    static class Pair<A, B> {
        B second;

        B second() {
            return second;
        }
    }

    static class Dest {
        String address;
    }

    static class User {
        void copyFromPair(Pair<String, Dest> pair) {
            pair.second().address = "x";
        }

        void copyFromBox(Box<Dest> box) {
            box.get().address = "y";
        }

        String readFromPair(Pair<String, Dest> pair) {
            return pair.second().address;
        }

        String readFromBox(Box<Dest> box) {
            return box.get().address;
        }
    }
}
