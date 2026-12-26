package com.example.rel.typeres;

/**
 * 覆盖「词法外层类的嵌套类型」：同级嵌套类、匿名类内部引用。
 */
public class Outer {

    public static class LexInner {
        public int hi() {
            return 1;
        }

        public static int shi() {
            return 2;
        }
    }

    static class Holder {
        private LexInner field;       // 词法外层嵌套类型

        int use() {
            return field.hi();        // 字段接收者
        }

        int useStatic() {
            return LexInner.shi();    // 静态访问
        }
    }

    private LexInner anonTarget;

    private Runnable task = new Runnable() {
        @Override
        public void run() {
            anonTarget.hi();          // 匿名类内引用外层字段
        }
    };
}
