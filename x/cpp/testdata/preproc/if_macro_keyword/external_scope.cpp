// 宏定义在其它头文件中且展开为空（本文件看不到 #define）。
// 归一化必须只置空宏名、保留 `(x > 0)`，否则留下无条件的裸 `if` 与块，
// 级联 ERROR 会把类外定义的 `struct SC::Box<VTable>::Impl` 整段吞掉。
template <typename VTable>
struct SC::Box<VTable>::Impl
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
