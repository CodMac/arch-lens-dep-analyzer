#ifndef QUALIFIER_ORDER_A_HPP
#define QUALIFIER_ORDER_A_HPP

namespace qo {

// 声明侧统一写「限定符在前」的规范顺序。
void east_const(const unsigned v);
void multi(const volatile unsigned v);
void ptr_east(const char* p);
const int* ret_ptr();

// 内置说明符顺序：声明侧规范，定义侧等价乱序。
void spec_order(unsigned long v);
void spec_short(unsigned short v);
unsigned long spec_ret();

struct S {
    void m(const int* p) const;
};

extern const unsigned g_global;

} // namespace qo

#endif
