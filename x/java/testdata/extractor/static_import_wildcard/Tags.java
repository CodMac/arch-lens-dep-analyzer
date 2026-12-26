package com.example.rel.static_import_wildcard;

/**
 * 提供可被通配静态导入（`import static Tags.*;`）的字段、方法与枚举，
 * 用于回归通配静态导入成员的解析。
 */
public class Tags {

    public static final byte INT = 98;
    public static final byte FLOAT = 99;
    public static final byte STRING = 107;

    public static int calc(int value) {
        return value + 1;
    }

    public enum Color {
        RED, GREEN
    }
}
