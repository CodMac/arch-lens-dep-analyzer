// `if <MACRO> (cond)` 未被识别/展开时会吞掉外层类模板的 `{`，
// 使整段命名空间/类型塌陷为某个后续函数的子树（QN 出现 `f()::SC::...`）。
// 归一化后应保持类模板与成员的正常作用域。
namespace SC {

template <typename VTable>
struct Segment
{
    struct Internal;
};

template <typename VTable>
struct Segment<VTable>::Internal
{
    static bool cond(int x)
    {
        if SC_LANGUAGE_IF_CONSTEXPR (x > 0)
        {
            return true;
        }
        return false;
    }

    static void after() {}
};

} // namespace SC
