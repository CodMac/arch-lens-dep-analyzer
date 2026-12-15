package com.example.rel.enclosing_method;

import java.util.function.Consumer;

// EnclosingMethod 溯源截断回归用例。
// 缺陷：Enricher 按标记类型优先级（先 .lambda 后 .block）找截断点，会把
//   Method.process(...).block$1.lambda$1 截成 ...process(...).block$1
// （应为最外层方法 ...process(...)）。
// 修复后按「最早出现的子作用域标记」截断（.block 出现在 .lambda 之前），
// 故 block 内再嵌 lambda 的动作关系其 enclosing_method 回到最外层方法。
public class EnclosingMethodSuite {

    private int counter;
    private String label;

    public void process(boolean flag) {
        if (flag) {
            // lambda 位于 if 体 block（process(...).block$1）之内：
            // lambda 自身的 QN 为 process(...).block$1.lambda$1，
            // 体内动作的 enclosing_method 必须回到 process(...)，而非中间的 block$1。
            Consumer<String> consumer = value -> {
                counter = value.length();                    // ASSIGN(counter) + CALL(String.length)
                label = value;                               // ASSIGN(label)
                int n = counter + compute(value.length());   // USE(counter) + CALL(compute)
                label = label + n;                           // ASSIGN(label) + USE(label) + USE(n)
            };
            consumer.accept("x"); // CALL 位于 block$1（非 lambda），enclosing_method 同样回到 process(...)
        }
    }

    private int compute(int x) {
        return x + counter;
    }
}
