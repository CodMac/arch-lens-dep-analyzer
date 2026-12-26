package com.example.rel.inheritednestedenum;

/**
 * 回归两类「继承成员类型」解析缺陷：
 *
 *  1. 实现类可按简单名引用父接口声明的嵌套类型：
 *     `public AssignmentType getType()` 中的 `AssignmentType` 必须绑定为
 *     `com.example.rel.inheritednestedenum.Assignment.AssignmentType`，
 *     而非保留裸名。
 *  2. 字段接收者（`assignment.getType()`）的类型必须取自字段声明类型
 *     （Assignment），不能因字段只有 FieldRawType 而退化为「当前最近类」，
 *     否则会命中本类同名重写方法、拿到未解析的返回类型，switch 分支标签
 *     的裸枚举常量随之无法补全。
 *
 * 参考真实案例 MapStruct MethodReference.getType()。
 */
public class MethodReference implements Assignment {

    private Assignment assignment;

    @Override
    public AssignmentType getType() {
        switch (assignment.getType()) {
            case DIRECT:
                return AssignmentType.MAPPED;
            case MAPPED:
                return AssignmentType.TYPE_CONVERTED;
            case TYPE_CONVERTED:
                return AssignmentType.DIRECT;
            default:
                return null;
        }
    }
}
