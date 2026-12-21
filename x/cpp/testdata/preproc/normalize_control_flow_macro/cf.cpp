#include "cf.h"
void f() {
  CF {
    g();
  }
}
RET_TYPE(X)
foo();
WRAP(Y)
bar();
