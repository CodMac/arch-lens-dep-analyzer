
namespace eastl {
template <typename T> constexpr bool is_nothrow_constructible_v = true;
}
struct Foo {};
template <bool B> struct Flag {};
void use() {
    Flag<eastl::is_nothrow_constructible_v<Foo>> flag;
    (void)flag;
}
