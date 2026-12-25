// 对象式宏展开为纯 lambda 捕获头：调用点的 `{...}` 是 lambda 体。
// 未把宏名等长改写为捕获头时，该表达式被解析为复合字面量并报 ERROR。
#define CAPTURE [&]

struct signal {
    template <typename F>
    void operator+=(F&&) {}
};

void connect(signal& sig) {
    sig += CAPTURE {
        int x = 1;
        (void)x;
    };
}
