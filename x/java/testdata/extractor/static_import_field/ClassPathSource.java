package com.example.rel.static_import_field;

import java.net.URL;
import java.util.HashMap;
import java.util.Map;

import static com.example.rel.static_import_field.Document.URL;

/**
 * 回归「import static 字段遮蔽同名类型 import」：
 *
 *   import java.net.URL;                                  // 类型导入
 *   import static com.example.rel.static_import_field.Document.URL; // 静态字段导入（Kind=Constant）
 *
 * 类型位置上的 URL 必须解析为类型导入 java.net.URL（参数类型、返回类型），
 * 值位置上的裸名 URL 必须解析为静态导入的字段 Document.URL（USE）。
 *
 * 参考真实案例 langchain4j ClassPathSource。
 */
public class ClassPathSource {

    private final URL url;
    private final Object key;

    public ClassPathSource(URL url, ClassLoader classLoader) {
        this.url = url;
        Map<String, Object> metadata = new HashMap<>();
        metadata.put(URL, url);   // 值位置：裸名 URL -> 静态导入字段 Document.URL
        this.key = metadata;
    }

    public URL url() {
        return url;
    }
}
