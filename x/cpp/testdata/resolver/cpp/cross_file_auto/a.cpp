/* 跨文件同名 QN：a.cpp 的 auto 变量与函数指针必须取本文件初始化器。 */
namespace cfa {

struct A {
    void run() {}
};

A make();
int add(int a, int b);

void use() {
    auto x = make();
    x.run();
    int (*op)(int, int) = add;
    op(1, 2);
}

} // namespace cfa
