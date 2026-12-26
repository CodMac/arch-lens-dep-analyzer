#include "a.hpp"

namespace qo {

// 定义侧故意写「限定符在后」的等价拼写，签名 QN 必须与声明侧一致。
void east_const(unsigned const v) { (void)v; }
void multi(volatile const unsigned v) { (void)v; }
void ptr_east(char const* p) { (void)p; }
int const* ret_ptr() { return nullptr; }
void spec_order(long unsigned v) { (void)v; }
void spec_short(short unsigned v) { (void)v; }
long unsigned spec_ret() { return 0; }
void S::m(int const* p) const { (void)p; }
unsigned const g_global = 5;

} // namespace qo
