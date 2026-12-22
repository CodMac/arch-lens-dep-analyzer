#define IF_DEBUG if (1)
#define IF_X if
#define IF_CONST if constexpr
#define GUARD(x) if (x)
#define LOOP for (;;)
#define FOREVER while (1)
#define OTHERWISE else
void f1() {
  IF_DEBUG { int a; } else { int b; }
  IF_DEBUG return;
  IF_X (1) { int c; } else { int d; }
  IF_CONST (true) { int e; } else { int f2; }
  if (2) { IF_DEBUG { int g; } else { int h; } }
  GUARD(1) { int i; } else { int j; }
}
void f2() { LOOP { break; } }
void f3() { FOREVER { break; } }
void f4() { if (1) { } OTHERWISE { } }
