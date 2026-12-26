package com.example.rel.typeres;

/**
 * 类型解析矩阵的基类：提供可被继承的嵌套类型、枚举、嵌套异常与再嵌套类型。
 */
public class Base {

    public enum Kind {
        A, B, C
    }

    public static class Inner {
        public static final int CONST = 1;

        public int hello() {
            return 1;
        }

        public static int sstatic() {
            return 2;
        }

        public static class Deep {
            public int deep() {
                return 3;
            }
        }
    }

    public static class NestedException extends Exception {
    }

    public static class Outer2 {
        public static class Nested2 {
            public int n2() {
                return 4;
            }
        }
    }
}
