#define MC_IF if
#define MC_CONSTEXPR_IF if constexpr
void f(int c, int d) {
  MC_IF (c) { int a = 1; } else if (d) { int b = 2; }
  MC_CONSTEXPR_IF (c) { int e = 3; } else { int g = 4; }
}
