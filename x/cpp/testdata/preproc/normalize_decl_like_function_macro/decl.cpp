#include "decl.h"
class C {
  DECLARE_PTR(Foo);
  DECLARE_CONST(int,
      foo = 1);
  DISABLE_COPY_AND_ASSIGN(C);
  void f() { ASSERT_EQ(1, 2); }
};
