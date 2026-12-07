// 重载声明：调用方与定义文件共享，使每个重载都有声明+定义两个条目。
#ifndef OVERLOAD_DECL_HPP_
#define OVERLOAD_DECL_HPP_

#include <string>

namespace ot {

struct Base {};
struct Derived : Base {};

void f(int);
void f(const char*);
void f(const std::string&);

void g(Base*);
void g(Derived*);

void h(int);
void h(int, int);

// 实参为外部方法调用（s.c_str() → const char*），验证内置返回类型表参与重载选择。
void q(const char*);
void q(const std::string&);

} // namespace ot

#endif // OVERLOAD_DECL_HPP_
