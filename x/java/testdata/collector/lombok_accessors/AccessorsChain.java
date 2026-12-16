package com.example.lombok.accessors;

import lombok.Data;
import lombok.Setter;
import lombok.experimental.Accessors;

// 类级 @Accessors(chain = true)：Lombok 合成的 setter 返回宿主类而非 void，
// 以支持 `new Chained().setA("x").setB(1)` 链式调用。
@Data
@Accessors(chain = true)
public class Chained {
    private String a;
    private int b;
}

// 对照类：不带 @Accessors，@Data 合成的 setter 仍返回 void。
@Data
class NotChained {
    private String a;
    private int b;
}

// 字段级 @Accessors 覆盖：x 的 setter 返回宿主类，y 的 setter 返回 void。
class FieldLevelChain {
    @Setter
    @Accessors(chain = true)
    private String x;

    @Setter
    private int y;
}
