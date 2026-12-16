package com.example.collector.array_spacing;

// 数组维度空白归一化回归样例：源码故意在类型与 [] 之间留空格（byte []、String []）。
// 方法 QN 与 parameters 必须归一化为规范形态（byte[] / String[]），
// 但 ] 之后的形参名分隔空格必须保留（String[] names）。
public class ArraySpacing {
    public byte [] copy(byte [] src, String [] names) {
        return src;
    }
}
