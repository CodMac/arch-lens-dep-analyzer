// 重载按实参类型选择：类型优先，个数兜底。
#include "overload_decl.hpp"

namespace ot {

void caller(int i, const char* s, const std::string& str, Derived* d, Base* b) {
  f(i);
  f(s);
  f(str);
  g(d);
  g(b);
  h(1);
  h(1, 2);
}

} // namespace ot
