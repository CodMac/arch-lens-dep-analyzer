package com.example.rel.static_import_method;

import static com.example.rel.static_import_method.ValidationUtils.ensureNotBlank;

/**
 * 回归「裸名调用静态导入方法」：构造器内 `ensureNotBlank(text, "text")` 为无 receiver 的
 * 裸名调用，应解析为内部方法 ValidationUtils.ensureNotBlank(String,String) 并产出 CALL。
 *
 * 参考真实案例 langchain4j EmbeddingParameter 紧凑构造器。
 */
public class EmbeddingParameter {

    private final String text;

    public EmbeddingParameter(String text) {
        ensureNotBlank(text, "text");   // 静态导入方法裸名调用
        this.text = text;
    }

    public String text() {
        return text;
    }
}
