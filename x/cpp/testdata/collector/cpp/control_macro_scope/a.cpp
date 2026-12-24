// 空展开宏出现在 while/switch/static_assert 与括号之间。
// 宏不展开时 tree-sitter 无法解析「关键字 + 标识符 + (…)」，
// 级联 ERROR 会吞掉类外定义的整个类型与成员（QN 出现 `f()::SC::…`）。
// 归一化应只置空宏名、保留条件表达式。
#define SC_LANGUAGE_IF_CONSTEXPR

namespace SC {

template <typename VTable>
struct ControlBox
{
    struct Impl;
};

template <typename VTable>
struct ControlBox<VTable>::Impl
{
    static bool run(int x)
    {
        while SC_LANGUAGE_IF_CONSTEXPR (x > 0)
        {
            --x;
        }
        switch SC_LANGUAGE_IF_CONSTEXPR (x)
        {
            default:
                break;
        }
        static_assert SC_LANGUAGE_IF_CONSTEXPR (x >= 0, "x must be non-negative");
        return true;
    }

    static void after() {}
};

} // namespace SC
