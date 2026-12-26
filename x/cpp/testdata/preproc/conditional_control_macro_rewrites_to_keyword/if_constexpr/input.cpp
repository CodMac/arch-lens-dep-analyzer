#define MC_IF if constexpr
void f(int c, int d) { MC_IF (c) { g(); } else if (d) { h(); } }
