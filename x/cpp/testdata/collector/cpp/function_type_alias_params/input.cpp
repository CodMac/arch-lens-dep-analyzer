// 函数类型（函数指针 / std::function 形）的形参名是类型的一部分，不是可引用变量。
// 这些名字出现在类型别名初始化器或字段类型里时，不得产出变量元素。
namespace demo {
struct error_info {};

typedef void (*fn_t)(const error_info& error, int arity);
using fn2_t = void (*)(const error_info& error);

struct holder {
    void (*cb)(int sz);
    using handler_t = void (*)(int code);
};

// 真实函数定义的形参仍然是变量。
void real(int named) {
    (void)named;
}
} // namespace demo
