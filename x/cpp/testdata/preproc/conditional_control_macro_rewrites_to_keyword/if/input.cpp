#define MC_IF if
void f(int c, int d) { MC_IF (c) { g(); } else if (d) { h(); } }
