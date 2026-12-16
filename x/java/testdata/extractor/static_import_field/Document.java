package com.example.rel.static_import_field;

/**
 * 提供可被 `import static` 的静态字段 URL（与类型 java.net.URL 简单名同名），
 * 用于回归「静态字段导入不得遮蔽同名类型导入」。
 */
public class Document {

    public static final String URL = "urn:document:url";
}
