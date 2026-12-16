package com.example.rel.static_import_method;

/**
 * 提供可被 `import static` 的静态方法，用于回归「裸名调用静态导入方法应产出 CALL」。
 */
public final class ValidationUtils {

    private ValidationUtils() {
    }

    public static void ensureNotBlank(String value, String name) {
        if (value == null || value.isBlank()) {
            throw new IllegalArgumentException(name + " must not be blank");
        }
    }
}
