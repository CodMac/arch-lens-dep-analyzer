// 函数名占位宏：宏展开体自带 `void method_name()`，宏调用整体处在函数声明符
// 位置（`auto test_method_(foo) {`）。等长改写为 `foo()` 后恢复函数定义。
#define TEST_METHOD_(method_name) struct method_name##_attr {}; void method_name()

class demo {
public:
    auto TEST_METHOD_(with_continue) {
        return true;
    }
};
