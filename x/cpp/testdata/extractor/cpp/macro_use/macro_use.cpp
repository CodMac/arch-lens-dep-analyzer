// 宏不展开，但宏的使用应链接到 MACRO 元素（USE）。
#define SQUARE(x) ((x) * (x))
#define FLAG 1

int use_macro(int v) {
    int a = SQUARE(v);
    int b = FLAG;
    return a + b;
}
