/* 跨文件同名 QN：b.cpp 的 auto 变量与函数指针必须取本文件初始化器。
   本文件比 a.cpp 长，使 a.cpp 的节点偏移越界，暴露跨文件取节点问题。 */
namespace cfa {

struct B {
    void run() {}
    int extra() const { return 0; }
};

B make();
int sub(int a, int b);

void use() {
    auto x = make();
    x.run();
    int (*op)(int, int) = sub;
    op(1, 2);
}

} // namespace cfa
