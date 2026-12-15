package com.example.binder;

import java.util.Map;

// parameters_with_qn 对含空格的泛型参数未解析回归用例。
// 缺陷：Binder 用 strings.Fields 要求参数恰好两段，`Map<String, Object> inputSchema`
// 被切成 3 段，原样留在 parameters_with_qn，造成「部分 QN、部分原始声明」的混合。
// 修复后统一用 helper.ExtractParamType 取类型并解析为 QN（java.util.Map）。
public class ParameterWithQNSuite {

    public void apply(Map<String, Object> inputSchema) {
    }

    public void merge(Map<String, Object> first, Map<String, Object> second) {
    }
}
