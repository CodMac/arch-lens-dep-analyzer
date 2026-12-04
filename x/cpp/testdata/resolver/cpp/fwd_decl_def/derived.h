/* 派生类头文件：对基类做模板前向声明（与 base.h 的定义同 QN）。 */
#ifndef RESOLVER_FWD_DECL_DEF_DERIVED_H
#define RESOLVER_FWD_DECL_DEF_DERIVED_H

namespace fd {

template <typename T>
class Base;

template <typename T>
class Derived : public Base<T> {
 public:
  void run();
};

} // namespace fd

#endif // RESOLVER_FWD_DECL_DEF_DERIVED_H
