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

// 外部方法调用作实参：s.c_str() 的类型取自内置返回类型表（const char*）。
void caller_external(const std::string& s) {
  q(s.c_str());
}

} // namespace ot
