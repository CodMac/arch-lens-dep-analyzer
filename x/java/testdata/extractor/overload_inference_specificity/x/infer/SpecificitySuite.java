package x.infer;

// 声明顺序刻意把更宽泛的类型放在前面：重载选择必须按 JLS「最具体方法」，
// 不能按声明顺序先到先得。每个场景独立方法，断言互不交叉满足。
public class SpecificitySuite {
    void pick(Object o) {}
    void pick(String s) {}

    void take(CharSequence c) {}
    void take(String s) {}

    void arr(Object[] o) {}
    void arr(String[] s) {}

    void pickNull(Object o) {}
    void pickNull(String s) {}

    void enumArg(Object o) {}
    void enumArg(Color c) {}

    void pPick(String s) { pick(s); }
    void pTake(String s) { take(s); }
    void pTakeCs(CharSequence cs) { take(cs); }
    void pArr(String[] sa) { arr(sa); }
    void pNull() { pickNull(null); }
    void pEnum() { enumArg(Color.RED); }

    enum Color { RED, GREEN }
}
