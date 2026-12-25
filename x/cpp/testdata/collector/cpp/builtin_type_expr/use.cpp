// GNU typeof / __typeof__ 类型说明符、MSVC __uuidof 表达式，均为编译器内建而非项目宏。
void f(void)
{
    typeof(int) a = 0;
    __typeof__(a) b = a;
    (void)b;
}

unsigned g(void)
{
    unsigned id = __uuidof(S);
    return id;
}

int h(int x)
{
    switch (x)
    {
    case 1 ... 5:
        return 1;
    default:
        return 0;
    }
}
