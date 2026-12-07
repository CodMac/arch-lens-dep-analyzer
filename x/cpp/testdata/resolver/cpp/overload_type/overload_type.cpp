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

// 尾部形参带默认值：t(s) 只传 1 个实参，仍应命中 2 形参重载（第二形参默认）。
void caller_default(const std::string& s) {
  t(s);
}

// 取地址实参：&local 的静态类型是 int*，应命中 t(int*)，
// 不能因剥掉 `&` 后按值类型不兼容而退化为个数兜底。
void caller_addr(int local) {
  t(&local);
}

} // namespace ot
