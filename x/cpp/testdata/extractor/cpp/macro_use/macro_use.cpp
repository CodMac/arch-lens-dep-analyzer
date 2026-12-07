// 宏不展开，但宏的使用应链接到 MACRO 元素（USE）。
#define SQUARE(x) ((x) * (x))
#define FLAG 1
#define FUNC_ONLY(x) (x)

int use_macro(int v) {
    int a = SQUARE(v);
    int b = FLAG;
    return a + b;
}

// 函数式宏名裸用（无 `(`）不是宏调用，不应产 USE。
int use_bare_func_macro() {
    return FUNC_ONLY;
}
