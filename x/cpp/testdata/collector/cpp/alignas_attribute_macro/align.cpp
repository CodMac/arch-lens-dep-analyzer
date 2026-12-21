#define ATTR alignas(16)
struct alignas(8) Bar { int y; };
struct ATTR Foo { int x; };
