#define PRAGMA_MACRO PRAGMA_IMPL(GCC ...)
#define PRAGMA_IMPL(x) _Pragma(#x)
#define INLINE_G [[gnu::always_inline]] static inline
PRAGMA_MACRO INLINE_G void f();
