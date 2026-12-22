package com.example.rel.inheritednestedenum;

/**
 * 接口内声明嵌套枚举，供实现类按简单名引用（继承来的成员类型）。
 */
public interface Assignment {

    enum AssignmentType {
        DIRECT, MAPPED, TYPE_CONVERTED
    }

    AssignmentType getType();
}
