package com.example.rel.annotation_wildcard;

import lombok.*;

/**
 * 回归「通配导入下的 Lombok 注解被 desugar 合成的同名嵌套类型抢占」：
 *
 *   import lombok.*;      // 通配类型导入（无单类型导入）
 *   @Builder              // 注解位置应解析为 lombok.Builder（外部）
 *   public class WildSugar
 *   // Lombok desugar 会合成 WildSugar.Builder（IsFormSugar=true），短名恰好为 Builder
 *
 * 修复前 ResolveTypeStrict 的文件内短名优先会把 @Builder 错绑到合成的 WildSugar.Builder。
 * 修复后：命中合成元素且其 lombok.annotation_type 与注解名一致、且存在 lombok.* 通配导入时，
 * 反推为外部 lombok.<注解名>。
 */
@Builder
@Getter
public class WildSugar {
    private String name;
}
