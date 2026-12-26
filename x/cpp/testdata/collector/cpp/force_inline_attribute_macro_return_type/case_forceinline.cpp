#define FORCE_INLINE inline __attribute__((always_inline))
FORCE_INLINE uint32_t f(int x) { return (uint32_t)x; }
