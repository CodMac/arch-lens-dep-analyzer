package x.infer;

class SuperBase {
    void supArg(Object o) {}
    void supArg(SuperBase b) {}
}

// `super` 实参的静态类型是直接父类型；若退化为 unknown，会在同元数重载
// 之间按声明顺序选中 Object 版。
class SuperArgSuite extends SuperBase {
    void pSuper() {
        supArg(super);
    }
}
