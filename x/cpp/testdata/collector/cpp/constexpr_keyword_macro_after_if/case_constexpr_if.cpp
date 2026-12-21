#define CONSTEXPR constexpr
namespace ns {
void f(){ if CONSTEXPR(true) { } }
struct S { int x; };
}
