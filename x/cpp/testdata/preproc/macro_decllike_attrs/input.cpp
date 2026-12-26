#define DECL_ATTR(x) [[nodiscard]] int x();
#define ATTR_TYPE [[nodiscard]] struct
#define PACKED _Pragma("pack(1)") struct
#define PROPERTIES union
#define WRAP_STRUCT struct
#define ASSERT_EQ(a, b) do { } while (0)
class K { DECL_ATTR(f); DECL_ATTR(g) };
ATTR_TYPE Foo { int a; };
PACKED Bar { int b; };
PROPERTIES { int c; int d; } pu;
WRAP_STRUCT Bz { int e; };
void h() { ASSERT_EQ(1, 2); }
