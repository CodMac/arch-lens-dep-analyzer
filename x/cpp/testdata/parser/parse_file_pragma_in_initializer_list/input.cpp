namespace outer {
namespace inner {
struct S { S(); int a; };
S::S()
    : a(0)
#ifdef _MSC_VER
# pragma warning(push)
#endif
    {}
void later() {}
}
}
