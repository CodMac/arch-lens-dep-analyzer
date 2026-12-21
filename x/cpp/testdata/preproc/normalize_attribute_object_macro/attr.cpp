#include "attr.h"
#define WRAP \
  API int wrapped
class C {
  API C() noexcept;
  API C& operator=(const C&);
  int* next_ ATTR;
  int guarded ATTR_CALL(unused);
  void f() { API static_cast<int>(x); }
};
