/* 调用表达式的模板实参应产 TYPE_ARG。 */

struct CtFoo {
    int v;
};

struct CtBox {
    template <typename T>
    void put(T v) {}
};

void ct_fn() {
    auto p = make_shared<CtFoo>();
    auto q = std::make_shared<CtFoo>();
    CtBox box;
    box.put<CtFoo>(CtFoo{});
}
