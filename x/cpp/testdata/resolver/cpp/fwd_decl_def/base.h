/* 基类定义：与 derived.h 中的前向声明同 QN，解析必须优先命中定义。 */
#ifndef RESOLVER_FWD_DECL_DEF_BASE_H
#define RESOLVER_FWD_DECL_DEF_BASE_H

namespace fd {

template <typename T>
class Base {
 public:
  int value() const { return 1; }
};

} // namespace fd

#endif // RESOLVER_FWD_DECL_DEF_BASE_H
