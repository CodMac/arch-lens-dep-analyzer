
namespace co {
constexpr int cache_line_size = 64;
}

template <int N>
struct IntParam { int value[N]; };

template <typename T>
struct TypeParam { T value; };

struct RealType {};

void use_non_type() {
    IntParam<co::cache_line_size> v{};
    (void)v;
}

void use_type() {
    TypeParam<RealType> w{};
    (void)w;
}
