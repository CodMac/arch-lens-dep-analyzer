package com.example.rel.static_import_wildcard;

import static com.example.rel.static_import_wildcard.Tags.*;

/**
 * 回归「通配静态导入（import static a.b.C.*;）的成员解析」：
 * 此前显式静态导入可见，而通配静态导入的字段/方法成员被整体跳过，
 * 裸名引用退化为外部符号（随后被 LevelBalanced 过滤，关系静默丢失）。
 *
 * 参考真实案例 JDA ExTermDecoder（`case INT:` 等 int 常量分支）。
 */
public class WildcardStaticUser {

    Object decode(int tag) {
        switch (tag) {
            case INT:
                return "i";
            case FLOAT:
                return "f";
            case STRING:
                return "s";
            default:
                return "x";
        }
    }

    String color(Color color) {
        switch (color) {
            case RED:
                return "r";
            default:
                return "g";
        }
    }

    byte fieldRef() {
        return INT;
    }

    int methodRef(int value) {
        return calc(value);
    }
}
