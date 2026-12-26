// 函数类型出现在表达式/返回类型上下文时，其形参名仍是类型的一部分，不是变量。
namespace demo {
// 强制转换目标类型里的函数类型形参名。
void cast_demo(void* p) {
    auto q = (void (*)(int cast_n))p;
    (void)q;
}

// sizeof 类型里的函数类型形参名。
void sizeof_demo() {
    auto s = sizeof(void (*)(int sizeof_n));
    (void)s;
}

// 返回函数指针的函数：内层函数类型的形参名不是被定义函数的形参。
void (*ret_f())(int ret_n) {
    return nullptr;
}

// 真实函数形参仍是变量。
void real(int real_n) {
    (void)real_n;
}
} // namespace demo
