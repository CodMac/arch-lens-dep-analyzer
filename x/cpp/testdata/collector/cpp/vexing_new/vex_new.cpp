/* `new T` 表达式实参的 most vexing parse：
   `T x(T(), new Facet);` 在块作用域是变量构造，不是函数声明。 */

struct VexFacet {};

struct VexLocale {
    VexLocale() {}
    VexLocale(int, VexFacet*) {}
};

void vex_new_user() {
    VexLocale loc(VexLocale(), new VexFacet);
}
