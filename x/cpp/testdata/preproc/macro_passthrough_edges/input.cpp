#define KEEP_ALL(...) __VA_ARGS__
#define KEEP_LAST(a, ...) __VA_ARGS__
#define KEEP_AFTER_TWO(a, b, ...) __VA_ARGS__
#define DECL_SEMI(...) __VA_ARGS__;

struct Widget {
    KEEP_LAST("msg", void legacy(int a, int b));
    void ok();
};

void use() {
    KEEP_LAST("msg", int x = 0);
    KEEP_ALL(int y = 1);
    KEEP_AFTER_TWO(1, 2, int z = 3);
    KEEP_LAST("a,b)", std::pair<int, int> p = {1, 2});
    KEEP_LAST("only");
    KEEP_LAST(
        "multi",
        int multi = 4
    );
}

DECL_SEMI(int q = 5)
