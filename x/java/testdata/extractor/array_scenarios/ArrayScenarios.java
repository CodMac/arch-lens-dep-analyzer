package com.example.rel.arrayscenarios;

import java.util.List;

public class ArrayScenarios {

    @interface Nullable {}

    public static class Box {
        public int value() { return 0; }
    }

    static Box[] boxesField = new Box[0];
    static byte @Nullable [] annField = new byte[0];

    // 数组重载优先声明：当实参类型推断退化为 unknown 时会错选先声明者。
    static String pick(Box[] b) { return "arr"; }
    static String pick(Box b) { return "one"; }

    static String matrix(int[][] m) { return "2d"; }
    static String matrix(int[] m) { return "1d"; }

    static String any(Object o) { return "obj"; }
    static String any(Object[] o) { return "arr"; }

    static void va(String s) {}
    static void va(String[]... s) {}

    static void gen(List<String>[] lists) {}
    static void gen2(java.util.Map<String, byte[]>[] maps) {}
    static void space(byte @Nullable [] data, int [ ] nums) {}

    record Holder(byte[] data, List<String>[] lists) {}

    static Box[] makeBoxes() { return new Box[0]; }

    void useArrayElement(Box[] boxes) { pick(boxes[0]); }
    void useFieldElement() { pick(boxesField[0]); }
    void useParenthesized(Box[] boxes) { pick((boxes[0])); }
    void useMethodArray() { pick(makeBoxes()); }

    void useNew2d() { matrix(new int[2][3]); }
    void useRow(int[][] m) { matrix(m[0]); }
    void useAll(int[][] m) { matrix(m); }

    void useObjectCovariance(String[] s) { any(s); }
    void useExactArray(Object[] o) { any(o); }
    void useScalarAny(Object o) { any(o); }

    void useVarargsArray(String[] s) { va(s); }
    void useVarargsScalar(String s) { va(s); }

    int useElementChain(Box[] boxes) { return boxes[0].value(); }

    int useSupplierElement(java.util.function.Supplier<Box[]> s) { return s.get()[0].value(); }

    boolean isArrayPattern(Object o) { return o instanceof String[] s && s.length > 0; }
}
