// `if <MACRO> (cond)`（宏展开为 constexpr）必须等长改写为 `if (cond)`，
// 否则 tree-sitter 无法解析，级联 ERROR 会吞掉后续类/命名空间作用域。
#define SC_LANGUAGE_IF_CONSTEXPR constexpr

int f(int x)
{
    if SC_LANGUAGE_IF_CONSTEXPR (x > 0)
    {
        return 1;
    }
    else if SC_LANGUAGE_IF_CONSTEXPR (x < 0)
    {
        return -1;
    }
    if (x == 0)
    {
        return 0;
    }
    return x;
}

// if constexpr 是真实关键字，必须原样保留（不得被当作宏置空）。
template <typename T>
int g()
{
    if constexpr (sizeof(T) > 0)
    {
        return 1;
    }
    return 0;
}

// 注释与字符串中的形态必须原样保留。
// if SC_LANGUAGE_IF_CONSTEXPR (keep comment)
const char* s = "if SC_LANGUAGE_IF_CONSTEXPR (keep string)";

// 预处理指令行（#if defined(...)）不受影响。
#if defined(SC_LANGUAGE_IF_CONSTEXPR)
#endif
