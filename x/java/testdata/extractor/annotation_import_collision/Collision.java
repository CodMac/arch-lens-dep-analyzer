package com.example.rel.annotation_import_collision;

import lombok.Builder;

import com.example.rel.annotation_import_collision.MyMarker;

/**
 * 回归「单类型导入的外部注解被文件内同名嵌套类抢占」缺陷：
 *
 *   import lombok.Builder;            // 外部注解导入
 *   @Builder                          // 注解位置：必须遵循单类型导入 -> lombok.Builder（外部）
 *   static class Builder {}           // 同文件内部嵌套类，短名恰好为 Builder，制造短名冲突
 *
 * 修复前 PreciseResolveType 的「文件内短名优先」会把 @Builder 错绑到
 * Collision.Builder（内部嵌套类）。修复后注解位置先遵循单类型导入：
 * 外部注解解析为 lombok.Builder（IsFormExternal=true），绝不指向内部 Collision.Builder。
 *
 * 同时验证内部注解导入（@MyMarker）仍正确解析回本包的内部注解元素。
 *
 * 参考真实案例 Lombok desugar 生成的 X.Builder 与 lombok.Builder 注解同名冲突。
 */
@Builder
@MyMarker
public class Collision {

    /** 制造短名 Builder 冲突的内部嵌套类。 */
    static class Builder {
    }
}
