// 提供重载定义，使每个重载同时存在声明与定义条目（QN 相同）。
// 类型匹配后若并列处理不当，声明/定义会退化为个数兜底而选错。
#include "overload_decl.hpp"

namespace ot {

void f(int) {}
void f(const char*) {}
void f(const std::string&) {}

void g(Base*) {}
void g(Derived*) {}

void h(int) {}
void h(int, int) {}

void q(const char*) {}
void q(const std::string&) {}

void t(int*) {}
void t(const std::string&, int) {}

} // namespace ot
