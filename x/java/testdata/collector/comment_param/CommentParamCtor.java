package com.example.collector.comment_param;

/**
 * 回归「形参列表内的注释不得被当作参数」：
 * 形参列表中的行注释既不能产生 parameters 条目，也不能污染构造器 QN。
 *
 * 参考真实案例 langchain4j FunctionMapperTest.Customer 构造器。
 */
public class CommentParamCtor {

    private final String a;
    private final String b;

    public CommentParamCtor(String a, String b
        // Address commentedOut
    ) {
        this.a = a;
        this.b = b;
    }

    public String join() {
        return a + b;
    }
}
